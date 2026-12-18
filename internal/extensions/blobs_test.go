package extensions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBlobStoreKeepsHandlesToTheirExtension(t *testing.T) {
	store := BlobStoreForHome(t.TempDir())
	first, err := store.Create("first", "notes.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Lookup("second", first.Handle); refusal(err) != "not_found" {
		t.Fatalf("another extension found the handle: %v", err)
	}
	if _, err := store.Lookup("first", "blob_nope"); refusal(err) != "not_found" {
		t.Fatalf("an unknown handle: %v", err)
	}
	again, err := store.Lookup("first", first.Handle)
	if err != nil || again != first {
		t.Fatalf("the owner lost its handle: %v", err)
	}
	if _, err := first.WriteAt([]byte("hello"), 0); err != nil {
		t.Fatal(err)
	}
	// A blob ends with its handle: nothing can be written through it, and
	// its file is gone.
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := first.WriteAt([]byte("late"), 0); refusal(err) != "invalid_request" {
		t.Fatalf("a write to a released blob: %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("a second release: %v", err)
	}
}

func TestBlobStoreRefusesWhatIsTooLargeBeforeWritingIt(t *testing.T) {
	home := t.TempDir()
	store := BlobStoreForHome(home)
	blob, err := store.Create("owner", "video.mp4", "video/mp4")
	if err != nil {
		t.Fatal(err)
	}
	// One byte at the far end of the cap would make the blob 512 MiB and one
	// byte: refused without a file growing to it.
	if _, err := blob.WriteAt([]byte("x"), maxBlobBytes); refusal(err) != "too_large" {
		t.Fatalf("a write past the cap: %v", err)
	}
	if _, err := blob.WriteAt([]byte("x"), -1); refusal(err) != "invalid_request" {
		t.Fatalf("a write at a negative offset: %v", err)
	}
	// A copy over its limit stops before writing what does not fit.
	if _, err := blob.CopyFrom(strings.NewReader("abcdef"), 4); refusal(err) != "too_large" || blob.Size() != 0 {
		t.Fatalf("a copy over its limit: %v, size %d", err, blob.Size())
	}
	info, err := os.Stat(filepath.Join(home, "extension-data", "owner", "blobs", blob.Handle))
	if err != nil || info.Size() != 0 {
		t.Fatalf("a refused write left %v bytes: %v", info, err)
	}

	// The count: the sixty-fifth blob of one extension is one too many.
	for count := 1; count < maxBlobCount; count++ {
		if _, err := store.Create("owner", "more.bin", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Create("owner", "one-too-many.bin", ""); refusal(err) != "too_large" {
		t.Fatalf("the sixty-fifth blob: %v", err)
	}
	if _, err := store.Create("another-owner", "fine.bin", ""); err != nil {
		t.Fatalf("the count of one extension bound another: %v", err)
	}

	// The total: one extension's blobs may hold 2 GiB between them. Sized
	// by hand, since making them is not what this is about.
	crowded := &BlobStore{home: t.TempDir(), blobs: map[string]*Blob{
		"blob_a": {Owner: "owner", size: maxBlobTotal - 10},
		"blob_b": {Owner: "owner", size: 0},
	}}
	if err := crowded.roomLocked("owner", 10); err != nil {
		t.Fatalf("up to the total: %v", err)
	}
	if refusal(crowded.roomLocked("owner", 11)) != "too_large" {
		t.Fatal("a write past the total was granted")
	}
}

func TestBlobStoreAttachesAHostFileWithoutMovingIt(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(path, []byte("a report"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := BlobStoreForHome(home)
	blob, err := store.Attach("owner", path, "report.pdf", "application/pdf")
	if err != nil {
		t.Fatal(err)
	}
	if !blob.Attached || blob.Size() != int64(len("a report")) {
		t.Fatalf("attached: %+v", blob)
	}
	reader, err := blob.Reader()
	if err != nil {
		t.Fatal(err)
	}
	content := make([]byte, blob.Size())
	if _, err := reader.ReadAt(content, 0); err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()
	if string(content) != "a report" {
		t.Fatalf("the attached blob reads %q", content)
	}
	// The file is the host's: the handle is read-only and ends without it.
	if _, err := blob.WriteAt([]byte("x"), 0); refusal(err) != "invalid_request" {
		t.Fatalf("a write to an attached blob: %v", err)
	}
	if _, err := blob.CopyFrom(strings.NewReader("x"), 10); refusal(err) != "invalid_request" {
		t.Fatalf("a copy into an attached blob: %v", err)
	}
	if err := blob.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("releasing the handle took the host's file: %v", err)
	}
}

func TestBlobStoreSweepsWhatNothingTouchedForADay(t *testing.T) {
	home := t.TempDir()
	store := BlobStoreForHome(home)
	forgotten, err := store.Create("owner", "old.bin", "")
	if err != nil {
		t.Fatal(err)
	}
	// A file another process left when it died: nothing in this process
	// holds it, and it is a day old.
	stale := filepath.Join(home, "extension-data", "owner", "blobs", "blob_stale")
	if err := os.WriteFile(stale, []byte("leftover"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-blobTTL - time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	// The sweep runs at most once a minute: the next one is made due.
	store.mu.Lock()
	store.swept = time.Time{}
	store.mu.Unlock()
	fresh, err := store.Create("owner", "new.bin", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the day-old file is still there: %v", err)
	}
	store.mu.Lock()
	forgotten.touched = old
	store.swept = time.Time{}
	store.mu.Unlock()
	if _, err := store.Create("owner", "another.bin", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Lookup("owner", forgotten.Handle); refusal(err) != "not_found" {
		t.Fatalf("a blob untouched for a day is still held: %v", err)
	}
	if _, err := os.Stat(forgotten.path); !os.IsNotExist(err) {
		t.Fatalf("the file of a swept blob is still there: %v", err)
	}
	if _, err := store.Lookup("owner", fresh.Handle); err != nil {
		t.Fatalf("a blob in use was swept: %v", err)
	}
}

func TestBlobNameAndMIME(t *testing.T) {
	for _, tc := range []struct{ given, name, mime string }{
		{given: "photo.webp", name: "photo.webp", mime: "image/webp"},
		{given: "../../etc/passwd", name: "passwd", mime: "application/octet-stream"},
		{given: `C:\Users\someone\report.pdf`, name: "report.pdf", mime: "application/octet-stream"},
		{given: "..", name: "file", mime: "application/octet-stream"},
		{given: "  ", name: "file", mime: "application/octet-stream"},
		{given: "a\x00b\u007f.txt", name: "ab.txt", mime: "application/octet-stream"},
	} {
		blob := &Blob{Name: blobName(tc.given), MIME: blobMIME(tc.mime)}
		if blob.Name != tc.name || blob.MIME != tc.mime {
			t.Fatalf("%q: name %q mime %q, want %q and %q", tc.given, blob.Name, blob.MIME, tc.name, tc.mime)
		}
	}
	for mime, want := range map[string]string{
		"TEXT/PLAIN; charset=utf-8":     "text/plain",
		"application/pdf":               "application/pdf",
		"application/vnd.api+json":      "application/vnd.api+json",
		"":                              "application/octet-stream",
		"text":                          "application/octet-stream",
		"text/plain/plain":              "application/octet-stream",
		"a/b\r\nX-Injected: 1":          "application/octet-stream",
		strings.Repeat("a", 129) + "/b": "application/octet-stream",
	} {
		if got := blobMIME(mime); got != want {
			t.Fatalf("blobMIME(%q) = %q, want %q", mime, got, want)
		}
	}
}

func TestBlobPublicationsAreIndependent(t *testing.T) {
	store := BlobStoreForHome(t.TempDir())
	first, _ := store.Create("owner", "first.txt", "")
	second, _ := store.Create("owner", "second.txt", "")
	firstPublication, err := store.Publish("owner", first.Handle, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	secondPublication, err := store.Publish("owner", second.Handle, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.Ticket(secondPublication.Path[strings.LastIndex(secondPublication.Path, "/")+1:]); err != nil {
		t.Fatalf("unrelated publication was revoked: %v", err)
	}
	if _, err := store.Lookup("owner", first.Handle); refusal(err) != "not_found" {
		t.Fatalf("released handle lookup: %v", err)
	}
	if _, err := first.WriteAt([]byte("late"), 0); refusal(err) != "invalid_request" {
		t.Fatalf("released handle write: %v", err)
	}
	token := firstPublication.Path[strings.LastIndex(firstPublication.Path, "/")+1:]
	if _, _, _, err := store.Ticket(token); err != nil {
		t.Fatal(err)
	}
}

func TestBlobTicketExpiryKeepsFileCoveredByAnotherTicket(t *testing.T) {
	store := BlobStoreForHome(t.TempDir())
	blob, _ := store.Create("owner", "report.txt", "")
	if _, err := blob.WriteAt([]byte("report"), 0); err != nil {
		t.Fatal(err)
	}
	first, _ := store.Publish("owner", blob.Handle, time.Hour)
	second, _ := store.Publish("owner", blob.Handle, time.Hour)
	firstToken := first.Path[strings.LastIndex(first.Path, "/")+1:]
	secondToken := second.Path[strings.LastIndex(second.Path, "/")+1:]
	_, firstPath, _, err := store.Ticket(firstToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := blob.Release(); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	ticket := store.tickets[firstToken]
	ticket.expiresAt = time.Now().Add(-time.Second)
	store.tickets[firstToken] = ticket
	store.mu.Unlock()
	if _, _, _, err := store.Ticket(firstToken); err == nil {
		t.Fatal("expired ticket resolved")
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Fatalf("the snapshot of an expired ticket is still there: %v", err)
	}
	_, secondPath, _, err := store.Ticket(secondToken)
	if err != nil {
		t.Fatalf("live ticket lost its file: %v", err)
	}
	if _, err := os.Stat(secondPath); err != nil {
		t.Fatalf("the snapshot of a live ticket was deleted: %v", err)
	}
}

func TestBlobPublicationIsAnImmutableSnapshot(t *testing.T) {
	store := BlobStoreForHome(t.TempDir())
	blob, err := store.Create("owner", "notes.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blob.WriteAt([]byte("hello"), 0); err != nil {
		t.Fatal(err)
	}
	publication, err := store.Publish("owner", blob.Handle, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	token := publication.Path[strings.LastIndex(publication.Path, "/")+1:]
	_, path, _, err := store.Ticket(token)
	if err != nil {
		t.Fatal(err)
	}
	if path == blob.path {
		t.Fatal("the publication serves the live blob file, not a snapshot")
	}
	// A write after the publication must not change what it serves.
	if _, err := blob.WriteAt([]byte("world"), 0); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "hello" {
		t.Fatalf("the publication mutated with the blob: %q", content)
	}
	// Releasing the blob deletes its file; the publication outlives it.
	if err := blob.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(blob.path); !os.IsNotExist(err) {
		t.Fatalf("the file of a released blob is still there: %v", err)
	}
	content, err = os.ReadFile(path)
	if err != nil || string(content) != "hello" {
		t.Fatalf("the publication did not outlive its blob: %q, %v", content, err)
	}
}

func TestBlobPublicationSurvivesTheOutboxFile(t *testing.T) {
	// An attached blob is the host's file, such as one an outbox hands out
	// and later deletes or moves: the publication must not die with it.
	outbox := filepath.Join(t.TempDir(), "outbox.pdf")
	if err := os.WriteFile(outbox, []byte("the document"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := BlobStoreForHome(t.TempDir())
	blob, err := store.Attach("owner", outbox, "outbox.pdf", "application/pdf")
	if err != nil {
		t.Fatal(err)
	}
	publication, err := store.Publish("owner", blob.Handle, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(outbox); err != nil {
		t.Fatal(err)
	}
	token := publication.Path[strings.LastIndex(publication.Path, "/")+1:]
	_, path, _, err := store.Ticket(token)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "the document" {
		t.Fatalf("the publication died with the outbox file: %q, %v", content, err)
	}
}

func TestBlobPublicationCountsAgainstTheTotal(t *testing.T) {
	// A snapshot is a copy on the operator's disk: its bytes count against
	// the same total the extension's blobs count against.
	home := t.TempDir()
	store := &BlobStore{home: home, blobs: map[string]*Blob{}, tickets: map[string]blobTicket{}}
	dir := filepath.Join(home, "extension-data", "owner", "blobs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "blob_small")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A blob another handle of the extension holds fills the total almost
	// up: the snapshot of even a small file has no room beside it.
	crowded := &Blob{Owner: "owner", Handle: "blob_crowd", size: maxBlobTotal - 15, store: store, path: path, touched: time.Now()}
	store.blobs[crowded.Handle] = crowded
	small := &Blob{Owner: "owner", Handle: "blob_small", size: 10, store: store, path: path, touched: time.Now()}
	store.blobs[small.Handle] = small
	if _, err := store.Publish("owner", small.Handle, time.Hour); refusal(err) != "too_large" {
		t.Fatalf("a snapshot past the total was granted: %v", err)
	}
	crowded.size = maxBlobTotal - 100
	if _, err := store.Publish("owner", small.Handle, time.Hour); err != nil {
		t.Fatalf("a snapshot inside the total: %v", err)
	}
}

func TestBlobPublishAndWriteRace(t *testing.T) {
	store := BlobStoreForHome(t.TempDir())
	blob, err := store.Create("owner", "raced.bin", "")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := 0; index < 200; index++ {
			_, _ = blob.WriteAt([]byte("chunk"), int64(index*5))
		}
	}()
	for index := 0; index < 50; index++ {
		if _, err := store.Publish("owner", blob.Handle, time.Hour); err != nil {
			t.Errorf("publish during writes: %v", err)
		}
	}
	<-done
}

func TestExistingBlobCanGrowAtCountLimit(t *testing.T) {
	store := BlobStoreForHome(t.TempDir())
	blobs := make([]*Blob, maxBlobCount)
	for index := range blobs {
		blob, err := store.Create("owner", "file.bin", "")
		if err != nil {
			t.Fatal(err)
		}
		blobs[index] = blob
	}
	if _, err := blobs[maxBlobCount-1].WriteAt([]byte("contents"), 0); err != nil {
		t.Fatalf("the 64th blob could not be filled: %v", err)
	}
	if _, err := blobs[0].WriteAt(nil, 100); err != nil {
		t.Fatal(err)
	}
	if got := blobs[0].Size(); got != 0 {
		t.Fatalf("empty write inflated size to %d", got)
	}
}

func TestBlobNameHandlesWindowsNamesAndUTF8(t *testing.T) {
	if got := blobName("CON"); got != "_CON" {
		t.Fatalf("reserved name %q", got)
	}
	if got := blobName("report. "); got != "report" {
		t.Fatalf("trailing dot %q", got)
	}
	if got := blobName(strings.Repeat("ё", 150)); len(got) > 200 || !strings.HasPrefix(got, "ё") {
		t.Fatalf("UTF-8 truncation produced %d bytes", len(got))
	}
}
