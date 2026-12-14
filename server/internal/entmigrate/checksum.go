package entmigrate

import (
	"errors"
	"fmt"
	"io/fs"
	"sort"

	"ariga.io/atlas/sql/migrate"
)

// VerifyDirChecksum validates that the local migration directory at dirPath
// contains an atlas.sum file whose hashes match all *.sql files in dirPath.
// It runs in pure Go via ariga.io/atlas/sql/migrate and does not require the
// atlas CLI binary.
func VerifyDirChecksum(dirPath string) error {
	dir, err := migrate.NewLocalDir(dirPath)
	if err != nil {
		return fmt.Errorf("open migration dir %q: %w", dirPath, err)
	}
	if err := migrate.Validate(dir); err != nil {
		return fmt.Errorf("validate %s/%s: %w", dirPath, migrate.HashFileName, err)
	}
	return nil
}

// HashDir computes the Atlas HashFile (atlas.sum contents) for all *.sql files
// in dirPath without modifying disk.
func HashDir(dirPath string) (migrate.HashFile, error) {
	dir, err := migrate.NewLocalDir(dirPath)
	if err != nil {
		return nil, fmt.Errorf("open migration dir %q: %w", dirPath, err)
	}
	sum, err := dir.Checksum()
	if err != nil {
		return nil, fmt.Errorf("checksum migration dir %q: %w", dirPath, err)
	}
	return sum, nil
}

// WriteDirChecksum computes and writes atlas.sum for dirPath.
func WriteDirChecksum(dirPath string) (migrate.HashFile, error) {
	dir, err := migrate.NewLocalDir(dirPath)
	if err != nil {
		return nil, fmt.Errorf("open migration dir %q: %w", dirPath, err)
	}
	sum, err := dir.Checksum()
	if err != nil {
		return nil, fmt.Errorf("checksum migration dir %q: %w", dirPath, err)
	}
	if err := migrate.WriteSumFile(dir, sum); err != nil {
		return nil, fmt.Errorf("write %s/%s: %w", dirPath, migrate.HashFileName, err)
	}
	return sum, nil
}

// VerifyFSChecksum validates atlas.sum inside an arbitrary fs.FS (for example
// an embed.FS or os.DirFS). If subdir is non-empty and not ".", validation is
// scoped to that subdirectory.
func VerifyFSChecksum(fsys fs.FS, subdir string) error {
	if fsys == nil {
		return errors.New("entmigrate: nil migration filesystem")
	}
	target := fsys
	if subdir != "" && subdir != "." {
		sub, err := fs.Sub(fsys, subdir)
		if err != nil {
			return fmt.Errorf("sub fs %q: %w", subdir, err)
		}
		target = sub
	}
	dir := &readOnlyFSDir{FS: target}
	if err := migrate.Validate(dir); err != nil {
		return fmt.Errorf("validate embedded %s: %w", migrate.HashFileName, err)
	}
	return nil
}

type readOnlyFSDir struct {
	fs.FS
}

func (d *readOnlyFSDir) WriteFile(string, []byte) error {
	return errors.New("entmigrate: read-only migration filesystem")
}

func (d *readOnlyFSDir) Files() ([]migrate.File, error) {
	names, err := fs.Glob(d.FS, "*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	files := make([]migrate.File, 0, len(names))
	for _, name := range names {
		data, err := fs.ReadFile(d.FS, name)
		if err != nil {
			return nil, fmt.Errorf("read %q: %w", name, err)
		}
		files = append(files, migrate.NewLocalFile(name, data))
	}
	return files, nil
}

func (d *readOnlyFSDir) Checksum() (migrate.HashFile, error) {
	files, err := d.Files()
	if err != nil {
		return nil, err
	}
	return migrate.NewHashFile(files)
}
