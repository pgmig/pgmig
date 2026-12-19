package pgmig

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/LeKovr/unionfs"
	"github.com/pgmig/gitinfo"
)

// Mark the handle returned by Open, so a second lookup cannot disagree
// with the file selected by unionfs.
type externalFile struct{ fs.File }

type diskFS struct{ fs.FS }

func (d diskFS) Open(name string) (fs.File, error) {
	f, err := d.FS.Open(name)
	if err != nil {
		return nil, err
	}
	return externalFile{f}, nil
}

func (d diskFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(d.FS, name)
}

type sources struct {
	fs.FS
	disk, embedded fs.FS
	info           gitinfo.Config
}

func newSources(cfg Config, embedded fs.FS) sources {
	disk := os.DirFS(cfg.Root)
	s := sources{
		FS: disk, disk: disk, embedded: embedded,
		info: gitinfo.Config{Root: cfg.Root, File: cfg.InfoFile, GitBin: cfg.GitBin},
	}
	if embedded != nil {
		s.FS = unionfs.FS{diskFS{disk}, embedded}
	}
	return s
}

// metadata returns the package identity and whether it has an embedded base.
// Read the disk manifest separately so a broken override cannot be hidden.
func (s sources) metadata(ctx context.Context, pkg string) (gitinfo.Info, bool, error) {
	if err := ctx.Err(); err != nil {
		return gitinfo.Info{}, false, err
	}
	if s.embedded != nil {
		dir, err := fs.Stat(s.embedded, pkg)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return gitinfo.Info{}, false, err
		}
		if err == nil && dir.IsDir() {
			info, err := s.info.Read(s.disk, pkg)
			if errors.Is(err, fs.ErrNotExist) {
				info, err = s.info.Read(s.embedded, pkg)
			}
			return info, true, err
		}
	}
	info, err := s.info.ReadOrMake(ctx, s.disk, pkg)
	return info, false, err
}
