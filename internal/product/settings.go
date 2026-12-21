package product

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

type values map[string]map[string]any
type preferences struct {
	ID     string `json:"id"`
	Values values `json:"extension_values"`
}

// Work on the YAML tree so placeholders and unrelated provider settings
// never pass through environment expansion or a running config snapshot.
func readValues(path string) (*yaml.Node, values, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var root yaml.Node
	if err = yaml.Unmarshal(data, &root); err != nil {
		return nil, nil, err
	}
	if len(root.Content) == 0 {
		return nil, values{}, nil
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("expected a configuration mapping")
	}
	var v values
	for i := 0; i < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "extension_values" {
			if err = doc.Content[i+1].Decode(&v); err != nil {
				return nil, nil, err
			}
		}
	}
	if v == nil {
		v = values{}
	}
	return &root, v, nil
}

func (r Release) writeValues(root *yaml.Node, v values) error {
	if err := config.ValidateExtensionValues(v); err != nil {
		return err
	}
	if root == nil {
		root = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	doc := root.Content[0]
	node := &yaml.Node{}
	if err := node.Encode(v); err != nil {
		return err
	}
	found := false
	for i := 0; i < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "extension_values" {
			doc.Content[i+1] = node
			found = true
		}
	}
	// The config watcher rejects an empty document on first launch.
	if !found && (len(doc.Content) == 0 || len(v) != 0) {
		doc.Content = append(doc.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "extension_values"}, node)
	}
	data, err := yaml.Marshal(root)
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(r.ConfigPath(), data, 0600)
}

func (r Release) migrate(old Release) error {
	var root *yaml.Node
	v := values{}
	versions := map[string]string{}
	if old.Dir != "" {
		var err error
		root, v, err = readValues(old.ConfigPath())
		if err != nil {
			return err
		}
		for _, e := range old.Entries {
			versions[e.ID] = e.Version
		}
	}
	for owner, fields := range r.Profile.Portable {
		if r.Profile.SHA256[owner] == "" {
			return fmt.Errorf("unknown portable owner %s", owner)
		}
		for key := range fields {
			if !keyPattern.MatchString(key) {
				return fmt.Errorf("invalid portable key")
			}
		}
	}
	for _, m := range r.Profile.Migrations {
		if r.Profile.SHA256[m.Extension] == "" || strings.TrimSpace(m.From) == "" {
			return fmt.Errorf("invalid migration")
		}
		fields := v[m.Extension]
		for src, dst := range m.Rename {
			if !keyPattern.MatchString(src) || !keyPattern.MatchString(dst) || m.Rename[dst] != "" {
				return fmt.Errorf("invalid migration keys")
			}
			if !compatible(versions[m.Extension], m.From) {
				continue
			}
			value, ok := fields[src]
			if !ok {
				continue
			}
			if _, exists := fields[dst]; exists {
				return fmt.Errorf("migration would overwrite %s.%s", m.Extension, dst)
			}
			fields[dst] = value
			delete(fields, src)
		}
	}
	return r.writeValues(root, v)
}

// Only booleans and explicitly enumerated public choices can travel. No
// provider data, free text, credentials, paths or executable settings.
func (r Release) portable(owner, key string, value any) bool {
	choices, ok := r.Profile.Portable[owner][key]
	if !ok {
		return false
	}
	switch x := value.(type) {
	case bool:
		return len(choices) == 0
	case string:
		return slices.Contains(choices, x)
	}
	return false
}

func (r Release) Export() ([]byte, error) {
	_, v, err := readValues(r.ConfigPath())
	if err != nil {
		return nil, err
	}
	out := values{}
	for owner, fields := range v {
		for key, value := range fields {
			if r.portable(owner, key, value) {
				if out[owner] == nil {
					out[owner] = map[string]any{}
				}
				out[owner][key] = value
			}
		}
	}
	return json.MarshalIndent(preferences{r.Profile.ID, out}, "", "  ")
}

func (r Release) Import(b []byte) error {
	var input preferences
	if len(b) > 256<<10 || decode(b, &input) != nil || input.ID != r.Profile.ID || input.Values == nil {
		return fmt.Errorf("invalid product preferences")
	}
	root, v, err := readValues(r.ConfigPath())
	if err != nil {
		return err
	}
	for owner, fields := range input.Values {
		for key, value := range fields {
			if !r.portable(owner, key, value) {
				return fmt.Errorf("setting is not portable")
			}
			if v[owner] == nil {
				v[owner] = map[string]any{}
			}
			v[owner][key] = value
		}
	}
	return r.writeValues(root, v)
}
