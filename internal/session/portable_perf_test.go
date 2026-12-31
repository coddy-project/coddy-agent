package session

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkPortableSession(b *testing.B) {
	for _, mb := range []int64{1, 32} {
		b.Run(fmt.Sprintf("%dMiB", mb), func(b *testing.B) {
			src, dst := archiveManager(b), archiveManager(b)
			id, dir := archiveSeed(b, src)
			path := filepath.Join(dir, "assets", "sample.bin")
			archivePut(b, dir, "assets/sample.bin", nil)
			if err := os.Truncate(path, mb<<20); err != nil {
				b.Fatal(err)
			}
			out, err := os.CreateTemp(b.TempDir(), "session-*.zip")
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = out.Close() }()
			if _, err := src.ExportSessionArchive(b.Context(), id, out); err != nil {
				b.Fatal(err)
			}
			dest := ArchiveDestination{CWD: b.TempDir()}
			for _, op := range []string{"preview", "export", "import", "merge"} {
				b.Run(op, func(b *testing.B) {
					b.SetBytes(mb << 20)
					b.ReportAllocs()
					for b.Loop() {
						switch op {
						case "merge":
							b.StopTimer()
							target, targetDir := archiveSeed(b, dst)
							if _, err := out.Seek(0, 0); err != nil {
								b.Fatal(err)
							}
							b.StartTimer()
							if _, err := dst.MergeSessionArchive(b.Context(), target, out); err != nil {
								b.Fatal(err)
							}
							b.StopTimer()
							if err := os.RemoveAll(targetDir); err != nil {
								b.Fatal(err)
							}
							b.StartTimer()
						case "import":
							if _, err := out.Seek(0, 0); err != nil {
								b.Fatal(err)
							}
							info, err := dst.ImportSessionArchive(b.Context(), out, dest)
							if err != nil {
								b.Fatal(err)
							}
							b.StopTimer()
							if err := os.RemoveAll(filepath.Join(dst.store.Root, info.ID)); err != nil {
								b.Fatal(err)
							}
							b.StartTimer()
						case "export":
							if _, err := src.ExportSessionArchive(b.Context(), id, io.Discard); err != nil {
								b.Fatal(err)
							}
						case "preview":
							if _, err := src.ExportSessionArchive(b.Context(), id, nil); err != nil {
								b.Fatal(err)
							}
						}
					}
				})
			}
		})
	}
}
