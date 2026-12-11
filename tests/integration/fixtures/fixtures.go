// Package fixtures builds the world an integration case runs against: an API
// surface holding Node and NodeDevice objects, the install evaluation that
// projects the declared pages, and the panel shell over the product's readings.
// It is cross-component wiring, so it lives outside the unit coverage scope and
// under tests/.
package fixtures

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/tsic404/kosd/api"
	"github.com/tsic404/kosd/api/v1beta1"
	"github.com/tsic404/kosd/pkg/extension"
	"github.com/tsic404/kosd/pkg/identity"
	"github.com/tsic404/kosd/pkg/markers"
	"github.com/tsic404/kosd/pkg/pages"
	"github.com/tsic404/kosd/pkg/write"
)

var (
	nodesResource = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	factsResource = schema.GroupVersionResource{
		Group:    api.Group,
		Version:  v1beta1.GroupVersion.Version,
		Resource: "nodedevices",
	}
)

// Cluster is the API surface the cases read.
type Cluster struct {
	// Dynamic holds the Node and NodeDevice objects.
	Dynamic *dynamicfake.FakeDynamicClient
}

// Start returns an empty cluster.
func Start() *Cluster {
	return &Cluster{Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			nodesResource: "NodeList",
			factsResource: "NodeDeviceList",
		})}
}

// Node creates one cluster node.
func (c *Cluster) Node(t *testing.T, name string) {
	t.Helper()
	object := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata":   map[string]any{"name": name},
	}}
	if _, err := c.Dynamic.Resource(nodesResource).Create(context.Background(), object, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create node %s: %v", name, err)
	}
}

// Layers are the four independent facts of one device entry.
type Layers struct {
	Present     bool
	Recognized  bool
	DriverReady bool
	Published   bool
}

// Occupancy is the system holding a device entry; an empty Reference means the
// collection did not name the object inside that system.
type Occupancy struct {
	Source    string
	Reference string
}

// Device is one device fact entry a case states.
type Device struct {
	Name       string
	Serial     string
	Model      string
	Kind       string
	Layers     *Layers
	Occupancy  *Occupancy
	ObservedAt *time.Time
}

// Collected creates the device fact object of one node; a nil observedAt states
// a fact object whose collection time is missing.
func (c *Cluster) Collected(t *testing.T, node string, observedAt *time.Time, devices ...Device) {
	t.Helper()
	entries := make([]v1beta1.DeviceFact, 0, len(devices))
	for _, device := range devices {
		layers := Layers{Present: true, Recognized: true, DriverReady: true, Published: true}
		if device.Layers != nil {
			layers = *device.Layers
		}
		entry := v1beta1.DeviceFact{
			Name: device.Name, Serial: device.Serial, Model: device.Model, Kind: device.Kind,
			IsPresent: layers.Present, IsRecognized: layers.Recognized,
			IsDriverReady: layers.DriverReady, IsPublished: layers.Published,
		}
		if device.Occupancy != nil {
			entry.Occupancy = &v1beta1.DeviceOccupancy{
				Source:    device.Occupancy.Source,
				Reference: device.Occupancy.Reference,
			}
		}
		if device.ObservedAt != nil {
			entry.ObservedAt = &metav1.Time{Time: *device.ObservedAt}
		}
		entries = append(entries, entry)
	}
	fact := v1beta1.NodeDevice{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1beta1.GroupVersion.String(), Kind: "NodeDevice"},
		ObjectMeta: metav1.ObjectMeta{Name: node},
		Spec: v1beta1.NodeDeviceSpec{
			Node:      node,
			Collector: "node-agent",
			Devices:   entries,
		},
	}
	if observedAt != nil {
		fact.Spec.ObservedAt = &metav1.Time{Time: *observedAt}
	}
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&fact)
	if err != nil {
		t.Fatalf("encode device facts of %s: %v", node, err)
	}
	if _, err := c.Dynamic.Resource(factsResource).Create(context.Background(), &unstructured.Unstructured{Object: object}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create device facts of %s: %v", node, err)
	}
}

// MarkInvalid puts the validator's validity marker on the stored fact object of
// one node.
func (c *Cluster) MarkInvalid(t *testing.T, node string) {
	t.Helper()
	object, err := c.Dynamic.Resource(factsResource).Get(context.Background(), node, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("read device facts of %s: %v", node, err)
	}
	labels := object.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels[markers.Invalid] = "true"
	object.SetLabels(labels)
	if _, err := c.Dynamic.Resource(factsResource).Update(context.Background(), object, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("mark device facts of %s invalid: %v", node, err)
	}
}

// Snapshot renders every object of the cluster, ordered by identity, so a case
// can show that a read or a refused write changed nothing.
func (c *Cluster) Snapshot(t *testing.T) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	for _, resource := range []schema.GroupVersionResource{nodesResource, factsResource} {
		list, err := c.Dynamic.Resource(resource).List(context.Background(), metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list %s: %v", resource.Resource, err)
		}
		items := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			encoded, err := json.Marshal(item.Object)
			if err != nil {
				t.Fatalf("encode %s: %v", resource.Resource, err)
			}
			items = append(items, string(encoded))
		}
		sort.Strings(items)
		snapshot[resource.Resource] = strings.Join(items, "\n")
	}
	return snapshot
}

// SameSnapshot reports whether two cluster snapshots are equal.
func SameSnapshot(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

// Component is one component request a case states.
type Component struct {
	// Name is the component object's name; the kernel identifies the product by
	// its declaration, never by this name.
	Name string
	// Declaration is what the package carries.
	Declaration extension.Declaration
	// IsDisabled is the component's disable request.
	IsDisabled bool
	// Created orders the install requests.
	Created time.Time
}

// Install evaluates the components as the extension host does: every request
// carries a package artifact, and the digest binds the package content.
func Install(t *testing.T, components ...Component) extension.Assessment {
	t.Helper()
	requests := make([]extension.Request, 0, len(components))
	for _, component := range components {
		content, digest, err := extension.Pack(component.Declaration, nil)
		if err != nil {
			t.Fatalf("pack declaration of %s: %v", component.Name, err)
		}
		requests = append(requests, extension.Request{
			Name:       component.Name,
			Created:    component.Created,
			IsDisabled: component.IsDisabled,
			Package: &extension.Package{
				Reference: component.Declaration.Identifier + "@" + component.Declaration.Version,
				Digest:    digest,
				Content:   content,
			},
		})
	}
	return extension.Evaluate(requests)
}

// Shell renders the pages the active components declare over the product's
// readings.
func Shell(assessment extension.Assessment, readings pages.Readings, now func() time.Time) *pages.Service {
	return pages.New(assessment.Registry, pages.Config{Readings: readings, Now: now})
}

// Session is the account a case reads as.
func Session(role write.Role) identity.Session {
	return identity.Session{Username: "operator", Role: role}
}

// PageIDs lists the page identities a shell offers for one role.
func PageIDs(service *pages.Service, role write.Role) []string {
	summaries := service.List(Session(role))
	ids := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		ids = append(ids, summary.ID)
	}
	return ids
}

// Contains reports whether values holds target.
func Contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// Without returns values without target.
func Without(values []string, target string) []string {
	kept := make([]string, 0, len(values))
	for _, value := range values {
		if value != target {
			kept = append(kept, value)
		}
	}
	return kept
}

// EqualStrings reports whether two ordered string lists are equal.
func EqualStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

// ItemOf returns one rendered item by identity.
func ItemOf(page pages.Page, id string) (pages.Item, bool) {
	for _, item := range page.Items {
		if item.ID == id {
			return item, true
		}
	}
	return pages.Item{}, false
}

// Wire decodes a page value as the browser receives it.
func Wire(t *testing.T, value any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode the page value: %v", err)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode the page value: %v", err)
	}
	return decoded
}

// Entries returns the object entries of a list field; an absent list is an
// empty one.
func Entries(t *testing.T, object map[string]any, key string) []map[string]any {
	t.Helper()
	raw, found := object[key]
	if !found || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		t.Fatalf("field %q = %T, want a list", key, raw)
	}
	entries := make([]map[string]any, 0, len(list))
	for index, entry := range list {
		decoded, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("entry %d of %q = %T, want an object", index, key, entry)
		}
		entries = append(entries, decoded)
	}
	return entries
}

// String returns one text field.
func String(t *testing.T, object map[string]any, key string) string {
	t.Helper()
	raw, found := object[key]
	if !found {
		t.Fatalf("object carries no %q field: %+v", key, object)
	}
	text, ok := raw.(string)
	if !ok {
		t.Fatalf("field %q = %T, want a string", key, raw)
	}
	return text
}

// Bool returns one boolean field.
func Bool(t *testing.T, object map[string]any, key string) bool {
	t.Helper()
	raw, found := object[key]
	if !found {
		t.Fatalf("object carries no %q field: %+v", key, object)
	}
	flag, ok := raw.(bool)
	if !ok {
		t.Fatalf("field %q = %T, want a boolean", key, raw)
	}
	return flag
}

// ByName indexes decoded entries by their name field.
func ByName(t *testing.T, entries []map[string]any) map[string]map[string]any {
	t.Helper()
	indexed := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		indexed[String(t, entry, "name")] = entry
	}
	return indexed
}
