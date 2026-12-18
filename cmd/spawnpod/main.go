// spawnpod is the controller and local Forgejo plugin entry point.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dmedovich/spawnpod/internal/config"
	"github.com/dmedovich/spawnpod/internal/controller"
	installationmodel "github.com/dmedovich/spawnpod/internal/installation"
	"github.com/dmedovich/spawnpod/internal/smoke"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

var version = "dev"

const usage = `SpawnPod runs Forgejo Actions jobs in Kubernetes Pods.

Usage
  spawnpod COMMAND [options]

Offline
  validate           Check an operator configuration
  render-admission   Print workload policy, limits and quota
  render-deployment  Print the controller and Runner installation
  version            Print the build version

Operations
  doctor             Check the installed policies, permissions and quotas
  smoke              Run a test job through the controller socket
  environments       List, inspect or preview cleanup of job environments
  upgrade            Plan, render or check an installation bundle
  serve              Start the controller and listen for Runner requests

Try "spawnpod validate --config deploy/config.example.yaml" without a cluster.
Use "spawnpod COMMAND --help" for options.`

const environmentsUsage = `Usage
  spawnpod environments list --config PATH
  spawnpod environments inspect --config PATH ID
  spawnpod environments cleanup --config PATH --dry-run

All three commands are read-only. Cleanup prints a preview.`

const upgradeUsage = `Usage
  spawnpod upgrade plan   --config PATH --image RUNTIME --runner-image RUNNER [--kubeconfig PATH]
  spawnpod upgrade render --config PATH --image RUNTIME --runner-image RUNNER --output-dir DIR [--check]
  spawnpod upgrade check  --config PATH --image RUNTIME --runner-image RUNNER --manifests DIR [--phase switch|ready]

Both images require a sha256 digest. The target defaults to this binary's version.
Plan runs offline unless you pass --kubeconfig. Render writes local files.
Check reads the cluster. Use "spawnpod upgrade COMMAND --help" for all options.`

func commandUsage(args []string, help string) error {
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(os.Stdout, help)
		return err
	}
	return errors.New(help)
}

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && args[0] == "version" {
		fmt.Println(version)
		return nil
	}
	if len(args) > 0 && args[0] == "upgrade" {
		return runUpgrade(args[1:])
	}
	if len(args) > 0 && args[0] == "environments" {
		return runEnvironments(args[1:])
	}
	if len(args) == 0 || (args[0] != "serve" && args[0] != "validate" && args[0] != "render-admission" && args[0] != "render-deployment" && args[0] != "doctor" && args[0] != "smoke") {
		return commandUsage(args, usage)
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	path := flags.String("config", "", "path to strict YAML configuration")
	var controllerImage, runnerImage *string
	if args[0] == "render-deployment" {
		controllerImage = flags.String("controller-image", "", "digest-pinned SpawnPod runtime image")
		runnerImage = flags.String("runner-image", "", "digest-pinned official Forgejo Runner v13.1.0 image")
	}
	asController, strict, installation := new(bool), new(bool), new(bool)
	if args[0] == "doctor" || args[0] == "serve" {
		asController = flags.Bool("as-controller", false, "impersonate the controller ServiceAccount with an admin kubeconfig")
	}
	if args[0] == "doctor" {
		strict = flags.Bool("strict", false, "treat warnings as failures")
		installation = flags.Bool("installation", false, "check Runner Secret, mounted config and infra quota using operator credentials")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *path == "" || flags.NArg() != 0 {
		return errors.New("--config PATH is required")
	}
	if *installation && *asController {
		return errors.New("--installation uses operator credentials, without --as-controller")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if args[0] == "validate" {
		fmt.Println("configuration valid")
		return nil
	}
	if args[0] == "render-deployment" {
		manifest, err := installationmodel.RenderDeployment(cfg, *controllerImage, *runnerImage)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(manifest)
		return err
	}
	if args[0] == "render-admission" {
		manifest, err := installationmodel.RenderAdmission(cfg)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(manifest)
		return err
	}
	if args[0] == "smoke" {
		profile, ok := cfg.Profiles["default"]
		if !ok {
			return errors.New("smoke requires a default profile")
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		smokeCtx, cancel := context.WithTimeout(ctx, 12*time.Minute)
		defer cancel()
		return smoke.Run(smokeCtx, cfg.Controller.SocketPath, profile.Image, "default", os.Stdout)
	}
	client, restConfig, err := configureClient(cfg, *asController)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	id := identity(cfg)
	if args[0] == "doctor" {
		contextName := "configured credentials"
		if *asController {
			contextName = "controller ServiceAccount impersonation"
		}
		fmt.Printf("Context: %s; version=%s binary.sha256=%s config.effective.sha256=%s architecture=%s\n", contextName, id.Version, id.BinarySHA256, id.EffectiveConfigSHA256, id.Architecture)
		checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return controller.DoctorWithOptions(checkCtx, cfg, client, os.Stdout, controller.DoctorOptions{Strict: *strict, Installation: *installation})
	}
	slog.Info("controller.startup", "version", id.Version, "binary_sha256", id.BinarySHA256, "effective_config_sha256", id.EffectiveConfigSHA256, "architecture", id.Architecture, "namespace", cfg.Kubernetes.Namespace, "lease_namespace", cfg.Kubernetes.LeaseNamespace)
	return controller.Run(ctx, cfg, client, restConfig, slog.Default())
}

func configureClient(cfg config.Config, asController bool) (kubernetes.Interface, *rest.Config, error) {
	if asController && cfg.Kubernetes.Kubeconfig == "" {
		return nil, nil, errors.New("--as-controller requires an explicit admin kubeconfig")
	}
	var restConfig *rest.Config
	var err error
	if cfg.Kubernetes.Kubeconfig == "" {
		restConfig, err = rest.InClusterConfig()
	} else {
		restConfig, err = clientcmd.BuildConfigFromFlags("", cfg.Kubernetes.Kubeconfig)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("configure Kubernetes client: %w", err)
	}
	if asController {
		namespace := cfg.Kubernetes.LeaseNamespace
		restConfig.Impersonate.UserName = "system:serviceaccount:" + namespace + ":spawnpod-controller"
		restConfig.Impersonate.Groups = []string{"system:serviceaccounts", "system:serviceaccounts:" + namespace, "system:authenticated"}
	}
	client, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	return client, restConfig, nil
}

func runEnvironments(args []string) error {
	if len(args) == 0 || (args[0] != "list" && args[0] != "inspect" && args[0] != "cleanup") {
		return commandUsage(args, environmentsUsage)
	}
	command := args[0]
	flags := flag.NewFlagSet("environments "+command, flag.ContinueOnError)
	path := flags.String("config", "", "path to strict YAML configuration")
	dryRun := flags.Bool("dry-run", false, "preview cleanup without modifying resources")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *path == "" || (command == "inspect" && flags.NArg() != 1) || (command != "inspect" && flags.NArg() != 0) || (command == "cleanup" && !*dryRun) || (command != "cleanup" && *dryRun) {
		return errors.New(environmentsUsage)
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	client, _, err := configureClient(cfg, false)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	retention, _ := cfg.TombstoneRetention()
	switch command {
	case "list":
		return controller.ListEnvironments(checkCtx, client, cfg.Kubernetes.Namespace, os.Stdout)
	case "inspect":
		return controller.InspectEnvironment(checkCtx, client, cfg.Kubernetes.Namespace, flags.Arg(0), os.Stdout, retention)
	default:
		return controller.PreviewCleanup(checkCtx, client, cfg.Kubernetes.Namespace, time.Now(), os.Stdout, retention)
	}
}
