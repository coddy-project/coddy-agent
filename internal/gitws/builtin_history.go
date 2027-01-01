package gitws

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func builtinHistory(ctx context.Context, dir string, offset, limit int) (HistoryPage, error) {
	page := HistoryPage{Commits: []Commit{}}
	if err := ctx.Err(); err != nil {
		return page, err
	}
	repo, err := openRepo(dir)
	if err != nil {
		return page, err
	}
	labels := map[plumbing.Hash][]string{}
	var starts []plumbing.Hash
	refs, err := repo.References()
	if err != nil {
		return page, err
	}
	defer refs.Close()
	var names []plumbing.ReferenceName
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := ref.Name().String()
		if strings.HasPrefix(n, "refs/heads/") || strings.HasPrefix(n, "refs/remotes/") || strings.HasPrefix(n, "refs/tags/") {
			if len(names) >= maxHistoryNodes {
				return fmt.Errorf("history exceeds reference limit")
			}
			names = append(names, ref.Name())
		}
		return nil
	})
	if err != nil {
		return page, err
	}
	sort.Slice(names, func(i, j int) bool { return names[i] < names[j] })
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		ref, e := repo.Reference(name, true)
		if e != nil {
			return page, e
		}
		h := ref.Hash()
		var expected plumbing.ObjectType
		var kind plumbing.ObjectType
		for depth := 0; ; depth++ {
			if err := ctx.Err(); err != nil {
				return page, err
			}
			obj, e := repo.Storer.EncodedObject(plumbing.AnyObject, h)
			if e != nil {
				return page, fmt.Errorf("read reference %s object %s: %w", name, h, e)
			}
			kind = obj.Type()
			if expected != plumbing.InvalidObject && kind != expected {
				return page, fmt.Errorf("reference %s object %s has type %s, expected %s", name, h, kind, expected)
			}
			if (kind == plumbing.TagObject || kind == plumbing.CommitObject) && obj.Size() > maxHistoryCommitBytes {
				return page, fmt.Errorf("reference %s object %s exceeds %d bytes", name, h, maxHistoryCommitBytes)
			}
			if kind != plumbing.TagObject {
				break
			}
			if depth >= 32 {
				return page, fmt.Errorf("tag chain too deep: %s", name)
			}
			tag, e := object.DecodeTag(repo.Storer, obj)
			if e != nil {
				return page, fmt.Errorf("read tag %s object %s: %w", name, h, e)
			}
			h = tag.Target
			expected = tag.TargetType
		}
		if kind != plumbing.CommitObject {
			if strings.HasPrefix(name.String(), "refs/tags/") && (kind == plumbing.TreeObject || kind == plumbing.BlobObject) {
				continue
			}
			return page, fmt.Errorf("reference %s does not point to a commit", name)
		}
		label := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(name.String(), "refs/heads/"), "refs/remotes/"), "refs/tags/")
		if strings.HasPrefix(name.String(), "refs/tags/") {
			label = "tag: " + label
		}
		labels[h] = append(labels[h], label)
		starts = append(starts, h)
	}
	if head, e := repo.Head(); e == nil {
		h := head.Hash()
		labels[h] = append([]string{"HEAD"}, labels[h]...)
		starts = append(starts, h)
	} else if !errors.Is(e, plumbing.ErrReferenceNotFound) {
		return page, e
	}
	shallowList, err := repo.Storer.Shallow()
	if err != nil {
		return page, err
	}
	shallow := make(map[plumbing.Hash]bool, len(shallowList))
	for _, h := range shallowList {
		shallow[h] = true
	}
	unique := map[plumbing.Hash]bool{}
	for _, h := range starts {
		unique[h] = true
	}
	if len(unique) == 1 {
		var first plumbing.Hash
		for h := range unique {
			first = h
		}
		result, linear, err := historyLinear(ctx, repo, first, shallow, labels, offset, limit)
		if err != nil {
			return page, err
		}
		if linear {
			return result, nil
		}
	}
	commits := map[plumbing.Hash]*historyNode{}
	queue := append([]plumbing.Hash(nil), starts...)
	for pos := 0; pos < len(queue); pos++ {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		h := queue[pos]
		if _, ok := commits[h]; ok {
			continue
		}
		if len(commits) >= maxHistoryNodes {
			return page, fmt.Errorf("history exceeds %d commits", maxHistoryNodes)
		}
		c, e := historyCommit(repo, h)
		if e != nil {
			return page, fmt.Errorf("read commit %s: %w", h, e)
		}
		node := &historyNode{hash: h, when: c.Committer.When.Unix(), order: len(commits)}
		if !shallow[h] {
			node.parents = c.ParentHashes
		}
		commits[h] = node
		if len(queue)+len(node.parents) > maxHistoryNodes*4 {
			return page, fmt.Errorf("history exceeds edge limit")
		}
		queue = append(queue, node.parents...)
	}
	for _, node := range commits {
		for _, p := range node.parents {
			commits[p].children++
		}
	}
	ready := &historyHeap{}
	for _, node := range commits {
		if node.children == 0 {
			heap.Push(ready, node)
		}
	}
	count := 0
	for ready.Len() > 0 {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		node := heap.Pop(ready).(*historyNode)
		if count >= offset {
			if len(page.Commits) == limit {
				page.HasMore = true
				break
			}
			c, err := historyCommit(repo, node.hash)
			if err != nil {
				return page, err
			}
			row, err := historyRow(c, node.parents, labels[node.hash])
			if err != nil {
				return page, err
			}
			page.Commits = append(page.Commits, row)
		}
		count++
		for _, p := range node.parents {
			parent := commits[p]
			parent.children--
			if parent.children == 0 {
				heap.Push(ready, parent)
			}
		}
	}
	return page, nil
}

// Limits keep malformed or extremely large repositories from exhausting memory.
const maxHistoryNodes = 1000000
const maxHistoryCommitBytes = 4 << 20

type historyNode struct {
	hash            plumbing.Hash
	parents         []plumbing.Hash
	when            int64
	order, children int
}
type historyHeap []*historyNode

func (h historyHeap) Len() int { return len(h) }
func (h historyHeap) Less(i, j int) bool {
	if h[i].when != h[j].when {
		return h[i].when > h[j].when
	}
	return h[i].order < h[j].order
}
func (h historyHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *historyHeap) Push(x any)   { *h = append(*h, x.(*historyNode)) }
func (h *historyHeap) Pop() any     { old := *h; n := len(old); x := old[n-1]; *h = old[:n-1]; return x }

func historyCommit(repo *git.Repository, hash plumbing.Hash) (*object.Commit, error) {
	obj, err := repo.Storer.EncodedObject(plumbing.CommitObject, hash)
	if err != nil {
		return nil, err
	}
	if obj.Size() > maxHistoryCommitBytes {
		return nil, fmt.Errorf("commit %s exceeds %d bytes", hash, maxHistoryCommitBytes)
	}
	return object.DecodeCommit(repo.Storer, obj)
}

// A single tip cannot have another branch interleaved before its first merge.
func historyLinear(ctx context.Context, repo *git.Repository, first plumbing.Hash, shallow map[plumbing.Hash]bool, labels map[plumbing.Hash][]string, offset, limit int) (HistoryPage, bool, error) {
	page := HistoryPage{Commits: []Commit{}}
	h := first
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return page, false, err
		}
		c, err := historyCommit(repo, h)
		if err != nil {
			return page, false, err
		}
		parents := c.ParentHashes
		if shallow[h] {
			parents = nil
		}
		if len(parents) > 1 {
			return page, false, nil
		}
		if i >= offset {
			if len(page.Commits) == limit {
				page.HasMore = true
				return page, true, nil
			}
			row, err := historyRow(c, parents, labels[h])
			if err != nil {
				return page, false, err
			}
			page.Commits = append(page.Commits, row)
		}
		if len(parents) == 0 {
			return page, true, nil
		}
		h = parents[0]
	}
}

func historyRow(c *object.Commit, parents []plumbing.Hash, refs []string) (Commit, error) {
	names := make([]string, 0, len(parents))
	for _, p := range parents {
		names = append(names, p.String())
	}
	if refs == nil {
		refs = []string{}
	}
	lines := strings.Split(strings.TrimSpace(strings.SplitN(c.Message, "\n\n", 2)[0]), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	date, err := time.Parse(time.RFC3339, c.Author.When.Format(time.RFC3339))
	if err != nil {
		return Commit{}, err
	}
	return Commit{Hash: c.Hash.String(), Parents: names, Subject: strings.Join(lines, " "), Author: c.Author.Name, Date: date, Refs: refs}, nil
}
