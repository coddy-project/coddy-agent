package llm

import (
	"crypto/sha256"
	"hash"
	"io"
)

const (
	responsesOutputIndex = iota
	responsesItemID
	responsesCallID
	responsesAliasKinds
)

type responsesCallAlias struct {
	kind  int
	index int64
	id    [32]byte
}

type responsesCallIdentity struct {
	keys            [responsesAliasKinds]responsesCallAlias
	name, namespace [32]byte
}

func (i *responsesCallIdentity) firstAlias() responsesCallAlias {
	for _, key := range i.keys {
		if key != (responsesCallAlias{}) {
			return key
		}
	}
	return responsesCallAlias{}
}

// Alias sets are joined only when an event explicitly links them. Each set
// can contain at most one index, one item ID and one call ID.
type responsesCallAliases map[responsesCallAlias]*responsesCallIdentity

func (a *responsesCallAliases) bind(index int64, itemID, callID, name, namespace string) (*responsesCallIdentity, bool) {
	keys := [responsesAliasKinds]responsesCallAlias{}
	if index >= 0 {
		keys[responsesOutputIndex] = responsesCallAlias{kind: responsesOutputIndex + 1, index: index}
	}
	if itemID != "" {
		keys[responsesItemID] = responsesCallAlias{kind: responsesItemID + 1, id: replayFieldDigest(itemID)}
	}
	if callID != "" {
		keys[responsesCallID] = responsesCallAlias{kind: responsesCallID + 1, id: replayFieldDigest(callID)}
	}
	if keys == ([responsesAliasKinds]responsesCallAlias{}) {
		return nil, true
	}
	identity := responsesCallIdentity{keys: keys, name: replayFieldDigest(name), namespace: replayFieldDigest(namespace)}
	var existing *responsesCallIdentity
	for _, key := range keys {
		if prior := (*a)[key]; prior != nil {
			if !identity.merge(*prior) {
				return nil, false
			}
			existing = prior
		}
	}
	if len(*a) >= responsesAliasKinds*maxResponsesObservedItems && existing == nil {
		return nil, false
	}
	if *a == nil {
		*a = make(responsesCallAliases)
	}
	if existing == nil {
		existing = new(responsesCallIdentity)
	}
	*existing = identity
	for _, key := range identity.keys {
		if key != (responsesCallAlias{}) {
			(*a)[key] = existing
		}
	}
	return existing, true
}

func (i *responsesCallIdentity) merge(other responsesCallIdentity) bool {
	for k, key := range other.keys {
		if key != (responsesCallAlias{}) {
			if i.keys[k] != (responsesCallAlias{}) && i.keys[k] != key {
				return false
			}
			i.keys[k] = key
		}
	}
	if other.namespace != ([32]byte{}) {
		if i.namespace != ([32]byte{}) && i.namespace != other.namespace {
			return false
		}
		i.namespace = other.namespace
	}
	if other.name != ([32]byte{}) {
		if i.name != ([32]byte{}) && i.name != other.name {
			return false
		}
		i.name = other.name
	}
	return true
}

type responsesArgumentFragment struct {
	key   responsesCallAlias
	value string
	done  bool
}

type responsesArgumentDigest struct {
	digest hash.Hash
	done   bool
}

// Every observed call identity must land on one output call. In particular,
// an added event can provide only an item ID, with its call ID revealed later.
func (s *responsesReplayStream) matchesCallAliases(output map[responsesCallAlias]string) bool {
	for _, identity := range s.callAliases {
		if _, ok := output[identity.keys[responsesCallID]]; !ok {
			return false
		}
	}
	return true
}

// Check the fragments in wire order, after all available aliases are known.
// A later event may establish that two previously separate fragment sequences
// belong to the same call; independent hashes cannot be joined in that order.
func (s *responsesReplayStream) checkArguments(output map[responsesCallAlias]string) bool {
	digests := make(map[*responsesCallIdentity]*responsesArgumentDigest)
	for _, fragment := range s.arguments {
		identity := s.callAliases[fragment.key]
		digest := digests[identity]
		if digest == nil {
			digest = &responsesArgumentDigest{digest: sha256.New()}
			digests[identity] = digest
			_, _ = io.WriteString(digest.digest, fragment.value)
		} else if digest.done {
			return false
		} else if fragment.done {
			if [32]byte(digest.digest.Sum(nil)) != sha256.Sum256([]byte(fragment.value)) {
				return false
			}
		} else {
			_, _ = io.WriteString(digest.digest, fragment.value)
		}
		digest.done = fragment.done
	}
	for identity, digest := range digests {
		args, ok := output[identity.keys[responsesCallID]]
		if !ok || [32]byte(digest.digest.Sum(nil)) != sha256.Sum256([]byte(args)) {
			return false
		}
	}
	return true
}
