package manager

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/reekoheek/aim/pkg/backend"
)

const (
	CurrentName        = "current"
	stagingPrefix      = ".staging-"
	pendingCurrentName = CurrentName + ".new"
	executableBits     = 0o111
	unknownBuildNumber = -1
	currentMarkerMode  = 0o644
)

type Build struct {
	Index   int
	Folder  string
	Path    string
	Build   string
	Variant string
	Stable  string
	Managed bool
	Number  int
	ModTime time.Time
}

type Store struct {
	Descriptor  backend.Descriptor
	Root        string
	Platform    backend.Platform
	UseSymlinks bool
}

func (s Store) MainBinaryPath(folder string) string {
	return filepath.Join(s.Root, folder, backend.ExecutableName(s.Descriptor.MainBinary, s.Platform.OS))
}

func (s Store) BuildPath(folder string) string {
	return filepath.Join(s.Root, folder)
}

func (s Store) Builds() ([]Build, error) {
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var builds []Build
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || name == CurrentName || entry.Type()&fs.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		if !s.hasMainBinary(name) {
			continue
		}
		builds = append(builds, s.describe(name))
	}
	sort.SliceStable(builds, func(left int, right int) bool {
		if builds[left].Number != builds[right].Number {
			return builds[left].Number > builds[right].Number
		}
		return builds[left].ModTime.After(builds[right].ModTime)
	})
	for index := range builds {
		builds[index].Index = index + 1
	}
	return builds, nil
}

func (s Store) hasMainBinary(folder string) bool {
	info, err := os.Stat(s.MainBinaryPath(folder))
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return s.Platform.OS == "windows" || info.Mode()&executableBits != 0
}

func (s Store) describe(folder string) Build {
	path := s.BuildPath(folder)
	build := Build{Folder: folder, Path: path, Number: unknownBuildNumber}
	if info, err := os.Stat(path); err == nil {
		build.ModTime = info.ModTime()
	}
	stamp := ReadStamp(path)
	build.Stable = stamp.Stable
	if tag, variant, ok := s.Descriptor.ParseFolderName(folder); ok {
		build.Build = tag
		build.Variant = variant
		build.Managed = true
		if number, ok := s.Descriptor.BuildNumber(tag); ok {
			build.Number = number
		}
	}
	return build
}

func (s Store) Current() (string, error) {
	path := filepath.Join(s.Root, CurrentName)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		return filepath.Base(filepath.Clean(target)), nil
	}
	if info.Mode().IsRegular() {
		content, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(content)), nil
	}
	return "", fmt.Errorf("%s is a real directory, not a link; move it aside first", path)
}

func (s Store) Activate(folder string) error {
	if _, err := s.Current(); err != nil {
		return err
	}
	pending := filepath.Join(s.Root, pendingCurrentName)
	if err := os.Remove(pending); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if s.UseSymlinks {
		if err := os.Symlink(folder, pending); err != nil {
			return err
		}
	} else if err := os.WriteFile(pending, []byte(folder+"\n"), currentMarkerMode); err != nil {
		return err
	}
	return os.Rename(pending, filepath.Join(s.Root, CurrentName))
}

func (s Store) Remove(build Build) error {
	return os.RemoveAll(build.Path)
}

func (s Store) NewStaging() (string, error) {
	if err := os.MkdirAll(s.Root, defaultDirectoryMode); err != nil {
		return "", err
	}
	return os.MkdirTemp(s.Root, stagingPrefix)
}

func DirectorySize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
