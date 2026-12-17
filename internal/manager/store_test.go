package manager

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/reekoheek/aim/pkg/backend"
)

var linuxPlatform = backend.Platform{OS: "linux", Arch: "amd64"}

func newTestStore(t *testing.T, descriptor backend.Descriptor) Store {
	t.Helper()
	return Store{Descriptor: descriptor, Root: t.TempDir(), Platform: linuxPlatform, UseSymlinks: runtime.GOOS != "windows"}
}

func addBuild(t *testing.T, store Store, folder string, stamp *Stamp) {
	t.Helper()
	path := filepath.Join(store.Root, folder)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, store.Descriptor.MainBinary), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "llama-cli"), []byte("cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if stamp != nil {
		if err := WriteStamp(path, *stamp); err != nil {
			t.Fatal(err)
		}
	}
}

func folders(builds []Build) []string {
	var names []string
	for _, build := range builds {
		names = append(names, build.Folder)
	}
	return names
}

func TestStoreBuilds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executable bits are not tracked on windows")
	}
	store := newTestStore(t, backend.LlamaCpp)
	addBuild(t, store, "b100-vulkan", nil)
	addBuild(t, store, "llama-b300-rocm", &Stamp{Stable: "v1.0.0"})
	addBuild(t, store, "b200-vulkan", nil)
	addBuild(t, store, "hand-made", nil)
	addBuild(t, store, ".staging-123", nil)
	if err := os.MkdirAll(filepath.Join(store.Root, "empty-folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Root, "b400-vulkan"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	nonExecutable := filepath.Join(store.Root, "b500-cpu")
	if err := os.MkdirAll(nonExecutable, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonExecutable, "llama-server"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	builds, err := store.Builds()
	if err != nil {
		t.Fatalf("Builds() error = %v", err)
	}

	want := []string{"llama-b300-rocm", "b200-vulkan", "b100-vulkan", "hand-made"}
	if got := folders(builds); !reflect.DeepEqual(got, want) {
		t.Fatalf("Builds() = %v, want %v", got, want)
	}
	first := builds[0]
	if first.Index != 1 || first.Build != "b300" || first.Variant != "rocm" || first.Stable != "v1.0.0" || !first.Managed {
		t.Fatalf("Builds()[0] = %+v", first)
	}
	if builds[3].Managed || builds[3].Index != 4 {
		t.Fatalf("hand-made build = %+v, want unmanaged index 4", builds[3])
	}
}

func TestStoreBuildsMissingRoot(t *testing.T) {
	store := Store{Descriptor: backend.LlamaCpp, Root: filepath.Join(t.TempDir(), "missing")}

	builds, err := store.Builds()

	if err != nil || builds != nil {
		t.Fatalf("Builds() = (%v, %v), want (nil, nil)", builds, err)
	}
}

func TestStoreCurrentAndActivate(t *testing.T) {
	tests := []struct {
		name        string
		useSymlinks bool
		prepare     func(t *testing.T, store Store)
		activate    string
		want        string
		wantErr     bool
	}{
		{name: "nothing active", want: ""},
		{name: "symlink activation", useSymlinks: true, activate: "b200-vulkan", want: "b200-vulkan"},
		{name: "marker activation", useSymlinks: false, activate: "b200-vulkan", want: "b200-vulkan"},
		{
			name:        "absolute llama-manager link",
			useSymlinks: true,
			prepare: func(t *testing.T, store Store) {
				if err := os.Symlink(filepath.Join(store.Root, "llama-b100-vulkan"), filepath.Join(store.Root, CurrentName)); err != nil {
					t.Fatal(err)
				}
			},
			want: "llama-b100-vulkan",
		},
		{
			name:        "swap replaces existing link",
			useSymlinks: true,
			prepare: func(t *testing.T, store Store) {
				if err := store.Activate("b100-vulkan"); err != nil {
					t.Fatal(err)
				}
			},
			activate: "b200-vulkan",
			want:     "b200-vulkan",
		},
		{
			name: "real directory refuses",
			prepare: func(t *testing.T, store Store) {
				if err := os.MkdirAll(filepath.Join(store.Root, CurrentName), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			activate: "b200-vulkan",
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.useSymlinks && runtime.GOOS == "windows" {
				t.Skip("symlinks need privileges on windows")
			}
			store := newTestStore(t, backend.LlamaCpp)
			store.UseSymlinks = tt.useSymlinks
			addBuild(t, store, "b100-vulkan", nil)
			addBuild(t, store, "b200-vulkan", nil)
			if tt.prepare != nil {
				tt.prepare(t, store)
			}
			if tt.activate != "" {
				err := store.Activate(tt.activate)
				if (err != nil) != tt.wantErr {
					t.Fatalf("Activate() error = %v, wantErr %v", err, tt.wantErr)
				}
				if tt.wantErr {
					return
				}
				if _, err := os.Lstat(filepath.Join(store.Root, pendingCurrentName)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("pending current left behind: %v", err)
				}
				if _, err := os.Stat(filepath.Join(store.Root, CurrentName, store.Descriptor.MainBinary)); tt.useSymlinks && err != nil {
					t.Fatalf("current does not resolve to the build: %v", err)
				}
			}
			got, err := store.Current()
			if err != nil {
				t.Fatalf("Current() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("Current() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStoreBuildsSortsUnmanagedByModTime(t *testing.T) {
	store := newTestStore(t, backend.LlamaCpp)
	addBuild(t, store, "older", nil)
	addBuild(t, store, "newer", nil)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(store.Root, "older"), past, past); err != nil {
		t.Fatal(err)
	}

	builds, err := store.Builds()

	if err != nil {
		t.Fatal(err)
	}
	if got := folders(builds); !reflect.DeepEqual(got, []string{"newer", "older"}) {
		t.Fatalf("Builds() = %v", got)
	}
}

func TestDirectorySize(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "a"), make([]byte, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(directory, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "sub", "b"), make([]byte, 5), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		path string
		want int64
	}{
		{name: "nested files", path: directory, want: 15},
		{name: "missing", path: filepath.Join(directory, "missing"), want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DirectorySize(tt.path); got != tt.want {
				t.Fatalf("DirectorySize() = %d, want %d", got, tt.want)
			}
		})
	}
}
