package session

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkPortableProject(b *testing.B) {
	for _, mb := range []int64{1, 32} {
		b.Run(fmt.Sprintf("%dMiB", mb), func(b *testing.B) {
			src := archiveManager(b)
			primary := b.TempDir()
			g := archiveProject(b, src, primary)
			archivePut(b, primary, "example.bin", nil)
			if err := os.Truncate(filepath.Join(primary, "example.bin"), mb<<20); err != nil {
				b.Fatal(err)
			}
			projectChat(b, src, primary, &g, false, "lunar notebook")
			info, err := src.ExportProjectArchive(b.Context(), g.ID, ProjectExportOptions{}, nil)
			if err != nil {
				b.Fatal(err)
			}
			opts := ProjectExportOptions{Review: info.Review}
			out, err := os.CreateTemp(b.TempDir(), "project-*.zip")
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = out.Close() }()
			if _, err := src.ExportProjectArchive(b.Context(), g.ID, opts, out); err != nil {
				b.Fatal(err)
			}
			for _, op := range []string{"preview", "export", "import"} {
				b.Run(op, func(b *testing.B) {
					b.SetBytes(mb << 20)
					b.ReportAllocs()
					for b.Loop() {
						var err error
						switch op {
						case "preview":
							_, err = src.ExportProjectArchive(b.Context(), g.ID, opts, nil)
						case "export":
							_, err = src.ExportProjectArchive(b.Context(), g.ID, opts, io.Discard)
						case "import":
							b.StopTimer()
							dst := archiveManager(b)
							if _, err := out.Seek(0, 0); err != nil {
								b.Fatal(err)
							}
							b.StartTimer()
							_, err = dst.ImportProjectArchive(b.Context(), out, ProjectImportOptions{})
							b.StopTimer()
							if err := os.RemoveAll(dst.Cfg().Paths.Home); err != nil {
								b.Fatal(err)
							}
							b.StartTimer()
						}
						if err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
