// The demo exercises the Forgejo adapter, engine and Kubernetes provider
// together. Only the Runner request and Kubernetes API are simulated.
package demo_test

import (
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dmedovich/spawnpod/internal/adapter/forgejo"
	pb "github.com/dmedovich/spawnpod/internal/adapter/forgejo/proto"
	"github.com/dmedovich/spawnpod/internal/config"
	"github.com/dmedovich/spawnpod/internal/engine"
	provider "github.com/dmedovich/spawnpod/internal/provider/kubernetes"
	"go.yaml.in/yaml/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestJobPolicyAndRecovery(t *testing.T) {
	ctx := t.Context()
	cfg, err := config.Load("../../deploy/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = config.InstallationConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	request := exampleRequest(t, cfg.Controller.SocketPath)
	client := fake.NewClientset()
	// client-go's tracker leaves server-assigned metadata empty. The store
	// requires a revision and the provider requires a UID for deletion.
	client.PrependReactor("create", "*", func(action ktesting.Action) (bool, runtime.Object, error) {
		obj := action.(ktesting.CreateAction).GetObject().(metav1.Object)
		obj.SetResourceVersion("1")
		obj.SetUID("demo-job")
		return false, nil, nil
	})
	namespace := cfg.Kubernetes.Namespace
	store := &provider.ConfigMapStore{Client: client, Namespace: namespace}
	newEngine := func() *engine.Engine {
		return &engine.Engine{
			Store: store, CleanupTimeout: time.Minute, Logger: slog.New(slog.DiscardHandler),
			Jobs: &provider.EngineJobs{Provider: &provider.Provider{Client: client, Namespace: namespace}},
		}
	}
	server, err := forgejo.New(newEngine(), store, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("Simulating runs-on: spawnpod with an in-memory Kubernetes API")
	request.Image = "registry.example.com/unapproved:latest"
	_, err = server.Create(ctx, request)
	if status.Code(err) != codes.InvalidArgument || len(client.Actions()) != 0 {
		t.Fatalf("expected rejection before any Kubernetes request, got %v", err)
	}
	t.Logf("Rejected %s before contacting Kubernetes (%s)", request.Image, status.Convert(err).Message())

	request.Image = request.LabelArg
	created, err := server.Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	record, err := store.Get(ctx, created.EnvironmentId)
	if err != nil || record.State != engine.StateProvisioning || record.Profile != "default" {
		t.Fatalf("expected default profile in provisioning, got %q in %q, err=%v", record.Profile, record.State, err)
	}
	pods := client.CoreV1().Pods(namespace)
	pod, err := pods.Get(ctx, record.Job.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := pod.Spec
	if pod.UID == "" || string(pod.UID) != record.Job.UID || pod.Labels["spawnpod.dev/network"] != "isolated" ||
		spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken ||
		len(spec.Containers) != 1 || spec.Containers[0].Image != request.Image {
		t.Fatal("job Pod differs from the approved isolated profile or its stored identity")
	}
	t.Logf("Created %s/%s with the approved image, isolated profile and no API token", namespace, pod.Name)

	// Simulate losing the controller between Runner's Create and Start RPCs.
	t.Logf("Restarting during %s with only the ConfigMap and Pod left", record.State)
	if err := newEngine().ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pods.Get(ctx, pod.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected Pod removal, got %v", err)
	}
	record, err = store.Get(ctx, created.EnvironmentId)
	if err != nil || record.State != engine.StateCleaned || record.CleanedAt.IsZero() {
		t.Fatalf("expected cleaned record, got %q, err=%v", record.State, err)
	}
	t.Logf("Removed the interrupted Pod and retained the %q record for retries", record.State)
}

// Keep the demo tied to the label, socket and timeout operators actually copy.
func exampleRequest(t *testing.T, socket string) *pb.CreateRequest {
	t.Helper()
	data, err := os.ReadFile("../../deploy/release/runner.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var example struct {
		Runner struct {
			Labels  []string
			Timeout time.Duration
		}
		Plugins map[string]struct {
			Address string
			Options map[string]string
		}
	}
	if err := yaml.Unmarshal(data, &example); err != nil {
		t.Fatal(err)
	}
	plugin := example.Plugins["spawnpod"]
	if plugin.Address != "unix://"+socket || len(example.Runner.Labels) != 1 {
		t.Fatal("expected one Runner label and the mounted controller socket")
	}
	image, ok := strings.CutPrefix(example.Runner.Labels[0], "spawnpod:spawnpod://")
	if !ok || image == "" {
		t.Fatal("expected a spawnpod label with the approved image")
	}
	return &pb.CreateRequest{Name: "smoke", LabelArg: image, BackendOptions: plugin.Options,
		EnvironmentTimeout: durationpb.New(example.Runner.Timeout)}
}
