package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/reekoheek/aim/internal/manager"
	"github.com/reekoheek/aim/pkg/backend"
)

type backendDependencies struct {
	source      manager.ReleaseSource
	environment manager.Environment
	platform    backend.Platform
}

func defaultBackendDependencies() backendDependencies {
	home, _ := os.UserHomeDir()
	return backendDependencies{
		source:      manager.NewGitHub(manager.TokenFromEnvironment(os.Getenv)),
		environment: manager.Environment{OS: runtime.GOOS, Home: home, Lookup: os.Getenv},
		platform:    backend.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH},
	}
}

func showHelp(cmd *cobra.Command, args []string) error {
	return cmd.Help()
}

type backendPaths struct {
	root   string
	binDir string
}

func newBackendCmd(dependencies backendDependencies) *cobra.Command {
	var paths backendPaths

	cmd := &cobra.Command{
		Use:   "backend",
		Short: "Install and list prebuilt backends (" + strings.Join(backend.Names(), ", ") + ")",
		Args:  cobra.NoArgs,
		RunE:  showHelp,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			cmd.SilenceUsage = true
		},
	}
	cmd.PersistentFlags().StringVar(&paths.root, "root", "", "backend root folder (default: <user data dir>/<backend>, env AIM_<BACKEND>_ROOT)")
	cmd.PersistentFlags().StringVar(&paths.binDir, "bin-dir", "", "folder for binary links (default: ~/.local/bin, env "+manager.BinDirEnv+")")

	for _, name := range backend.Names() {
		descriptor, _ := backend.Lookup(name)
		cmd.AddCommand(newBackendDescriptorCmd(descriptor, dependencies, &paths))
	}

	return cmd
}

func newBackendDescriptorCmd(descriptor backend.Descriptor, dependencies backendDependencies, paths *backendPaths) *cobra.Command {
	cmd := &cobra.Command{
		Use:   descriptor.Name,
		Short: "Manage " + descriptor.Name + " prebuilt releases from github.com/" + descriptor.Repository,
		Args:  cobra.NoArgs,
		RunE:  showHelp,
	}

	newManager := func(command *cobra.Command) (*manager.Manager, error) {
		root, err := dependencies.environment.Root(descriptor.Name, paths.root)
		if err != nil {
			return nil, fmt.Errorf("resolve backend root: %w", err)
		}
		binDir, err := dependencies.environment.BinDir(paths.binDir)
		if err != nil {
			return nil, fmt.Errorf("resolve bin dir: %w", err)
		}
		backendManager := manager.New(descriptor, dependencies.source, dependencies.platform, root, binDir)
		backendManager.Output = command.OutOrStdout()
		return backendManager, nil
	}

	cmd.AddCommand(
		newBackendListCmd(newManager),
		newBackendInstallCmd(descriptor, newManager),
	)

	return cmd
}

type managerFactory func(command *cobra.Command) (*manager.Manager, error)

func newBackendListCmd(newManager managerFactory) *cobra.Command {
	options := manager.ListOptions{Limit: manager.DefaultListLimit}
	var all bool

	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List installed builds and available upstream releases",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			backendManager, err := newManager(cmd)
			if err != nil {
				return err
			}
			if all {
				options.Limit = manager.AllListLimit
			}
			return backendManager.List(cmd.Context(), options)
		},
	}
	cmd.Flags().IntVarP(&options.Limit, "limit", "n", manager.DefaultListLimit, "number of upstream builds to show")
	cmd.Flags().BoolVarP(&all, "all", "a", false, fmt.Sprintf("show %d upstream builds", manager.AllListLimit))
	cmd.Flags().BoolVarP(&options.Local, "local", "l", false, "installed builds only, no network")

	return cmd
}

func newBackendInstallCmd(descriptor backend.Descriptor, newManager managerFactory) *cobra.Command {
	options := manager.InstallOptions{}

	cmd := &cobra.Command{
		Use:   "install [VERSION]",
		Short: "Download a build, switch to it and remove the others",
		Long:  installLongHelp(descriptor),
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			backendManager, err := newManager(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				options.Version = args[0]
			}
			return backendManager.Install(cmd.Context(), options)
		},
	}
	cmd.Flags().StringVar(&options.Variant, "variant", "", "prebuilt variant: "+strings.Join(descriptor.Variants, ", ")+" (default: variant of the active build, else "+descriptor.DefaultVariant+")")
	cmd.Flags().BoolVar(&options.DryRun, "dry-run", false, "print the resolved asset URL only")
	cmd.Flags().BoolVarP(&options.Force, "force", "f", false, "download again even if the build is already installed")

	return cmd
}

func installLongHelp(descriptor backend.Descriptor) string {
	lines := []string{"Download a " + descriptor.Name + " build, switch to it and remove the other installed builds.", "", "VERSION:"}
	if descriptor.SupportsStable() {
		lines = append(lines,
			"  latest | stable   newest build (default)",
			"  dev | nightly     newest build",
			"  vX.Y.Z            that stable release, resolved to its build",
			"  bNNNNN | NNNNN    that build",
		)
	} else {
		lines = append(lines,
			"  latest | dev      newest build (default)",
			"  master-NNNN-<sha> that build",
			"  NNNN              the build with that number",
		)
	}
	return strings.Join(lines, "\n")
}
