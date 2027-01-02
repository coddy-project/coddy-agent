package workspace

import (
	"testing"
	"time"
)

func TestProjectArchiveSerializesOtherProjectSaves(t *testing.T) {
	home, main, other := t.TempDir(), t.TempDir(), t.TempDir()
	done := make(chan error, 1)
	var finished bool
	_, err := CreateWithSessions(home, main, Group{Name: "Orbit"}, func(Group) error {
		started := make(chan struct{})
		go func() {
			close(started)
			_, err := SaveGuarded(home, other, Group{Name: "Orbit"}, "", false)
			done <- err
		}()
		<-started
		select {
		case err := <-done:
			finished = true
			t.Errorf("another project changed during import publication: %v", err)
		case <-time.After(150 * time.Millisecond):
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !finished {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
