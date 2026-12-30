package config

import (
	"errors"

	"github.com/EvilFreelancer/coddy-agent/credentials"
)

type credentialRef struct{ purpose, target, ref string }

// CredentialEdit owns only the records created by this save. The old records
// remain usable until the new configuration has actually been installed.
type CredentialEdit struct {
	host    *credentials.Host
	created []credentialRef
}

func (c *Config) StageCredentials() (*CredentialEdit, error) {
	e := &CredentialEdit{host: c.Paths.Credentials}
	if e.host == nil {
		return e, nil
	}
	put := func(purpose, target string, value, ref *string) error {
		fresh, err := e.host.Put(purpose, target, *value)
		if err != nil {
			return err
		}
		e.created = append(e.created, credentialRef{purpose, target, fresh})
		*value, *ref = "", fresh
		return nil
	}
	for i := range c.Providers {
		p := &c.Providers[i]
		if p.APIKey != "" {
			if err := put(providerKey, p.credentialTarget(), &p.APIKey, &p.APIKeyRef); err != nil {
				return e, err
			}
		}
	}
	for i := range c.HTTPServer.Remotes {
		r := &c.HTTPServer.Remotes[i]
		if r.Token != "" {
			if err := put(remoteToken, r.credentialTarget(), &r.Token, &r.TokenRef); err != nil {
				return e, err
			}
		}
	}
	return e, nil
}

func (c *Config) credentialRefs() map[credentialRef]bool {
	refs := map[credentialRef]bool{}
	for _, p := range c.Providers {
		if p.APIKeyRef != "" {
			refs[credentialRef{providerKey, p.credentialTarget(), p.APIKeyRef}] = true
		}
	}
	for _, r := range c.HTTPServer.Remotes {
		if r.TokenRef != "" {
			refs[credentialRef{remoteToken, r.credentialTarget(), r.TokenRef}] = true
		}
	}
	return refs
}

// Finish drops staged records on abort, or superseded records on commit.
// Compare against the actual installed document, including concurrent edits.
func (e *CredentialEdit) Finish(previous, installed *Config) error {
	if e.host == nil {
		return nil
	}
	var retained map[credentialRef]bool
	remove := e.created
	if installed != nil {
		retained = installed.credentialRefs()
		for ref := range previous.credentialRefs() {
			remove = append(remove, ref)
		}
	}
	var result error
	for _, r := range remove {
		if retained[r] {
			continue
		}
		result = errors.Join(result, e.host.Delete(r.purpose, r.target, r.ref))
	}
	return result
}
