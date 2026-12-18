package manager

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/reekoheek/aim/pkg/backend"
)

func llamaArchive(t *testing.T, build string) []byte {
	return buildTarGz(t, []testEntry{
		{name: "llama-" + build + "/", dir: true, mode: 0o755},
		{name: "llama-" + build + "/llama-server", body: build, mode: 0o755},
		{name: "llama-" + build + "/llama-cli", body: build, mode: 0o755},
		{name: "llama-" + build + "/libggml-base.so", body: "lib", mode: 0o755},
	})
}

func llamaInstallReleases(t *testing.T) []fakeRelease {
	vulkan := func(build string) map[string][]byte {
		return map[string][]byte{"llama-" + build + "-bin-ubuntu-vulkan-x64.tar.gz": llamaArchive(t, build)}
	}
	withRocm := vulkan("b400")
	withRocm["llama-b400-bin-ubuntu-rocm-7.0-x64.tar.gz"] = llamaArchive(t, "b400")
	return []fakeRelease{
		{tag: "b500", assets: vulkan("b500")},
		{tag: "v2.0.0", assets: map[string][]byte{"nightly-tag.txt": []byte("b500")}},
		{tag: "b400", assets: withRocm},
		{tag: "b300", assets: vulkan("b300")},
		{tag: "b200", assets: vulkan("b200")},
		{tag: "b100", assets: map[string][]byte{"llama-b100-bin-ubuntu-x64.tar.gz": llamaArchive(t, "b100")}},
		{tag: "b050", assets: map[string][]byte{"llama-b050-bin-ubuntu-vulkan-x64.tar.gz": []byte("not an archive")}},
		{tag: "b040", assets: map[string][]byte{"llama-b040-bin-ubuntu-vulkan-x64.tar.gz": buildTarGz(t, []testEntry{{name: "llama-b040/readme", body: "x", mode: 0o644}})}},
	}
}

type managerFixture struct {
	manager *Manager
	fake    *fakeGitHub
	output  *bytes.Buffer
	root    string
	binDir  string
}

func newManagerFixture(t *testing.T) managerFixture {
	t.Helper()
	fake := newFakeGitHub(t, "v2.0.0", llamaInstallReleases(t))
	base := t.TempDir()
	root := filepath.Join(base, "llama.cpp")
	binDir := filepath.Join(base, "bin")
	descriptor := withRepository(backend.LlamaCpp)
	manager := New(descriptor, fake.client(), linuxPlatform, root, binDir)
	manager.Store.UseSymlinks = runtime.GOOS != "windows"
	output := &bytes.Buffer{}
	manager.Output = output
	return managerFixture{manager: manager, fake: fake, output: output, root: root, binDir: binDir}
}

func (f managerFixture) install(t *testing.T, options InstallOptions) {
	t.Helper()
	if err := f.manager.Install(context.Background(), options); err != nil {
		t.Fatalf("Install(%+v) error = %v\n%s", options, err, f.output)
	}
}

func (f managerFixture) current(t *testing.T) string {
	t.Helper()
	current, err := f.manager.Store.Current()
	if err != nil {
		t.Fatal(err)
	}
	return current
}

func (f managerFixture) exists(folder string) bool {
	_, err := os.Stat(filepath.Join(f.root, folder))
	return err == nil
}

func TestManagerInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses linux assets and symlinks")
	}

	tests := []struct {
		name          string
		before        []InstallOptions
		manualFolder  bool
		options       InstallOptions
		wantErr       string
		wantCurrent   string
		wantFolders   []string
		wantGone      []string
		wantOutput    []string
		wantNoOutput  []string
		wantDownloads int
	}{
		{
			name:         "no version installs newest build",
			options:      InstallOptions{},
			wantCurrent:  "b500-vulkan",
			wantFolders:  []string{"b500-vulkan"},
			wantOutput:   []string{"current -> b500-vulkan"},
			wantNoOutput: []string{"v2.0.0 ->"},
		},
		{
			name:         "dry run prints url only",
			options:      InstallOptions{Version: "b300", DryRun: true},
			wantGone:     []string{"b300-vulkan"},
			wantOutput:   []string{"dry-run", "/download/b300/llama-b300-bin-ubuntu-vulkan-x64.tar.gz"},
			wantNoOutput: []string{"downloading"},
		},
		{
			name:        "installs a specific build",
			options:     InstallOptions{Version: "b300"},
			wantCurrent: "b300-vulkan",
			wantOutput:  []string{"current -> b300-vulkan"},
		},
		{
			name:        "stable version resolves to its build",
			options:     InstallOptions{Version: "v2.0.0"},
			wantCurrent: "b500-vulkan",
			wantOutput:  []string{"v2.0.0 -> b500"},
		},
		{
			name:          "keeps variant of the active build",
			before:        []InstallOptions{{Version: "b400", Variant: "rocm"}},
			options:       InstallOptions{Version: "b400"},
			wantCurrent:   "b400-rocm",
			wantDownloads: 1,
		},
		{
			name:        "removes other managed builds",
			before:      []InstallOptions{{Version: "b300"}},
			options:     InstallOptions{Version: "b400"},
			wantCurrent: "b400-vulkan",
			wantFolders: []string{"b400-vulkan"},
			wantGone:    []string{"b300-vulkan"},
			wantOutput:  []string{"removed b300-vulkan"},
		},
		{
			name:          "same build already installed skips download",
			before:        []InstallOptions{{Version: "b300"}},
			options:       InstallOptions{Version: "b300"},
			wantCurrent:   "b300-vulkan",
			wantFolders:   []string{"b300-vulkan"},
			wantOutput:    []string{"b300-vulkan already installed", "current -> b300-vulkan"},
			wantNoOutput:  []string{"downloading"},
			wantDownloads: 1,
		},
		{
			name:          "force re-downloads the same build",
			before:        []InstallOptions{{Version: "b300"}},
			options:       InstallOptions{Version: "b300", Force: true},
			wantCurrent:   "b300-vulkan",
			wantFolders:   []string{"b300-vulkan"},
			wantOutput:    []string{"downloading", "current -> b300-vulkan"},
			wantNoOutput:  []string{"already installed"},
			wantDownloads: 2,
		},
		{
			name:         "dry run reports an installed build",
			before:       []InstallOptions{{Version: "b300"}},
			options:      InstallOptions{Version: "b300", DryRun: true},
			wantFolders:  []string{"b300-vulkan"},
			wantOutput:   []string{"dry-run: b300-vulkan already installed"},
			wantNoOutput: []string{"downloading"},
		},

		{
			name:         "keeps hand placed folders",
			manualFolder: true,
			options:      InstallOptions{Version: "b400"},
			wantCurrent:  "b400-vulkan",
			wantFolders:  []string{"b400-vulkan", "manual-build"},
		},
		{
			name:    "missing variant lists builds that have it",
			options: InstallOptions{Version: "b500", Variant: "rocm"},
			wantErr: "newest builds that do: b400",
		},
		{
			name:    "unknown variant",
			options: InstallOptions{Variant: "opencl"},
			wantErr: `unknown llama.cpp variant "opencl"`,
		},
		{
			name:    "invalid version",
			options: InstallOptions{Version: "banana"},
			wantErr: "not a llama.cpp version",
		},
		{
			name:    "corrupt archive",
			options: InstallOptions{Version: "b050"},
			wantErr: "extract",
		},
		{
			name:     "archive without main binary",
			options:  InstallOptions{Version: "b040"},
			wantErr:  "contains no llama-server",
			wantGone: []string{"b040-vulkan"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newManagerFixture(t)
			for _, options := range tt.before {
				fixture.install(t, options)
			}
			if tt.manualFolder {
				addBuild(t, fixture.manager.Store, "manual-build", nil)
			}
			fixture.output.Reset()

			err := fixture.manager.Install(context.Background(), tt.options)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Install() error = %v, want it to contain %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("Install() error = %v\n%s", err, fixture.output)
			}
			if tt.wantCurrent != "" && fixture.current(t) != tt.wantCurrent {
				t.Fatalf("current = %q, want %q", fixture.current(t), tt.wantCurrent)
			}
			for _, folder := range tt.wantFolders {
				if !fixture.exists(folder) {
					t.Fatalf("%s missing", folder)
				}
			}
			for _, folder := range tt.wantGone {
				if fixture.exists(folder) {
					t.Fatalf("%s should not exist", folder)
				}
			}
			for _, text := range tt.wantOutput {
				if !strings.Contains(fixture.output.String(), text) {
					t.Fatalf("output %q does not contain %q", fixture.output, text)
				}
			}
			for _, text := range tt.wantNoOutput {
				if strings.Contains(fixture.output.String(), text) {
					t.Fatalf("output %q contains %q", fixture.output, text)
				}
			}
			if tt.wantDownloads > 0 && len(fixture.fake.downloads) != tt.wantDownloads {
				t.Fatalf("downloads = %v, want %d", fixture.fake.downloads, tt.wantDownloads)
			}
			entries, _ := os.ReadDir(fixture.root)
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), stagingPrefix) {
					t.Fatalf("staging folder %s left behind", entry.Name())
				}
			}
		})
	}
}

func TestManagerInstallWritesStampAndLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bin links are not used on windows")
	}
	fixture := newManagerFixture(t)

	fixture.install(t, InstallOptions{Version: "v2.0.0"})

	if stamp := ReadStamp(filepath.Join(fixture.root, "b500-vulkan")); stamp != (Stamp{Build: "b500", Variant: "vulkan", Stable: "v2.0.0"}) {
		t.Fatalf("stamp = %+v", stamp)
	}
	content, err := os.ReadFile(filepath.Join(fixture.binDir, "llama-server"))
	if err != nil || string(content) != "b500" {
		t.Fatalf("bin/llama-server = %q (%v), want b500", content, err)
	}
	if _, err := os.Lstat(filepath.Join(fixture.binDir, "libggml-base.so")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shared library was linked: %v", err)
	}
}

func TestManagerList(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses symlinks")
	}

	tests := []struct {
		name         string
		options      ListOptions
		wantOutput   []string
		wantNoOutput []string
	}{
		{
			name:         "local only",
			options:      ListOptions{Local: true},
			wantOutput:   []string{"Installed", "*  1  b500-vulkan", "active v2.0.0", "2  b100-cpu", "manual-build", "manual"},
			wantNoOutput: []string{"Available"},
		},
		{
			name:       "with upstream",
			options:    ListOptions{Limit: 2},
			wantOutput: []string{"Available", "stable", "v2.0.0    -> b500", "installed: vulkan", "b400", "build"},
			wantNoOutput: []string{
				"b300 ",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newManagerFixture(t)
			addBuild(t, fixture.manager.Store, "b500-vulkan", &Stamp{Build: "b500", Variant: "vulkan", Stable: "v2.0.0"})
			addBuild(t, fixture.manager.Store, "b100-cpu", &Stamp{Build: "b100", Variant: "cpu"})
			addBuild(t, fixture.manager.Store, "manual-build", nil)
			if err := fixture.manager.Store.Activate("b500-vulkan"); err != nil {
				t.Fatal(err)
			}
			fixture.output.Reset()
			fixture.fake.downloads = nil

			if err := fixture.manager.List(context.Background(), tt.options); err != nil {
				t.Fatalf("List() error = %v", err)
			}

			for _, text := range tt.wantOutput {
				if !strings.Contains(fixture.output.String(), text) {
					t.Fatalf("output does not contain %q:\n%s", text, fixture.output)
				}
			}
			for _, text := range tt.wantNoOutput {
				if strings.Contains(fixture.output.String(), text) {
					t.Fatalf("output contains %q:\n%s", text, fixture.output)
				}
			}
			if tt.options.Local && len(fixture.fake.downloads) != 0 {
				t.Fatalf("local list hit the network: %v", fixture.fake.downloads)
			}
		})
	}
}

func TestHumanSize(t *testing.T) {
	tests := []struct {
		name  string
		bytes int64
		want  string
	}{
		{name: "bytes", bytes: 512, want: "512B"},
		{name: "kilobytes", bytes: 2048, want: "2K"},
		{name: "megabytes", bytes: 3 * 1024 * 1024 / 2, want: "1.5M"},
		{name: "gigabytes", bytes: 5 * 1024 * 1024 * 1024, want: "5.0G"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HumanSize(tt.bytes); got != tt.want {
				t.Fatalf("HumanSize() = %q, want %q", got, tt.want)
			}
		})
	}
}
