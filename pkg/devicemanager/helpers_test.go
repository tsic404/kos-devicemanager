package devicemanager

import (
	"context"
	"encoding/json"
	"sort"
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
	"github.com/tsic404/kosd/pkg/write"
)

var (
	testNodesResource = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	testFactsResource = schema.GroupVersionResource{
		Group:    api.Group,
		Version:  v1beta1.GroupVersion.Version,
		Resource: "nodedevices",
	}
)

// testCluster is an in-memory API surface holding the Node and NodeDevice
// objects the product reads; no server, network or device is involved.
type testCluster struct {
	dynamic *dynamicfake.FakeDynamicClient
}

func newTestCluster() *testCluster {
	return &testCluster{dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			testNodesResource: "NodeList",
			testFactsResource: "NodeDeviceList",
		})}
}

func (c *testCluster) node(t *testing.T, name string) {
	t.Helper()
	object := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata":   map[string]any{"name": name},
	}}
	if _, err := c.dynamic.Resource(testNodesResource).Create(context.Background(), object, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create node %s: %v", name, err)
	}
}

// testLayers are the four independent fact layers of one device entry.
type testLayers struct {
	Present     bool
	Recognized  bool
	DriverReady bool
	Published   bool
}

// testOccupancy is the system holding a device entry; an empty Reference means
// the collection did not name the object inside that system.
type testOccupancy struct {
	Source    string
	Reference string
}

// testDevice is one device entry a test states.
type testDevice struct {
	Name       string
	Serial     string
	Model      string
	Kind       string
	Layers     *testLayers
	Occupancy  *testOccupancy
	ObservedAt *time.Time
}

// collected creates the device fact object of one node. A nil observedAt states
// a fact object whose collection time is missing.
func (c *testCluster) collected(t *testing.T, node string, observedAt *time.Time, devices ...testDevice) {
	t.Helper()
	entries := make([]v1beta1.DeviceFact, 0, len(devices))
	for _, device := range devices {
		layers := testLayers{Present: true, Recognized: true, DriverReady: true, Published: true}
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
	if _, err := c.dynamic.Resource(testFactsResource).Create(context.Background(), &unstructured.Unstructured{Object: object}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create device facts of %s: %v", node, err)
	}
}

// markInvalid puts the validator's validity marker on the stored fact object of
// one node.
func (c *testCluster) markInvalid(t *testing.T, node string) {
	t.Helper()
	object, err := c.dynamic.Resource(testFactsResource).Get(context.Background(), node, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("read device facts of %s: %v", node, err)
	}
	labels := object.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels[markers.Invalid] = "true"
	object.SetLabels(labels)
	if _, err := c.dynamic.Resource(testFactsResource).Update(context.Background(), object, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("mark device facts of %s invalid: %v", node, err)
	}
}

func (c *testCluster) readings(now time.Time) *Readings {
	return &Readings{Dynamic: c.dynamic, Now: func() time.Time { return now }}
}

// read resolves one declared item and fails the case on a control-plane error.
func (c *testCluster) read(t *testing.T, now time.Time, itemID string) (any, time.Time) {
	t.Helper()
	reading, failure := c.readings(now).Read(context.Background(), guestSession(), extension.PageItem{ID: itemID})
	if failure != nil {
		t.Fatalf("read item %q: %+v", itemID, failure)
	}
	return reading.Value, reading.ObservedAt
}

func guestSession() identity.Session {
	return identity.Session{Username: "operator", Role: write.RoleGuest}
}

// declaredItem returns one item the device page declares.
func declaredItem(t *testing.T, id string) extension.PageItem {
	t.Helper()
	for _, item := range DevicesPage().Items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("the device page declares no item %q", id)
	return extension.PageItem{}
}

func summariesOf(t *testing.T, value any) []nodeSummary {
	t.Helper()
	holder, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("node summary value = %T, want a map", value)
	}
	rows, ok := holder["nodes"].([]nodeSummary)
	if !ok {
		t.Fatalf("node summary rows = %T, want []nodeSummary", holder["nodes"])
	}
	return rows
}

func deviceListOf(t *testing.T, value any) deviceList {
	t.Helper()
	list, ok := value.(deviceList)
	if !ok {
		t.Fatalf("device list value = %T, want deviceList", value)
	}
	return list
}

func alertsOf(t *testing.T, value any) []layerAlert {
	t.Helper()
	list, ok := value.(layerAlertList)
	if !ok {
		t.Fatalf("alert value = %T, want layerAlertList", value)
	}
	return list.Alerts
}

func staleOf(t *testing.T, value any) []staleDevice {
	t.Helper()
	list, ok := value.(factStalenessList)
	if !ok {
		t.Fatalf("staleness value = %T, want factStalenessList", value)
	}
	return list.Devices
}

func wire(t *testing.T, value any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode the value: %v", err)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode the value: %v", err)
	}
	return decoded
}

func wireEntries(t *testing.T, object map[string]any, key string) []map[string]any {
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

func wireObject(t *testing.T, object map[string]any, key string) map[string]any {
	t.Helper()
	raw, found := object[key]
	if !found {
		t.Fatalf("object carries no %q field: %+v", key, object)
	}
	nested, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("field %q = %T, want an object", key, raw)
	}
	return nested
}

func wireString(t *testing.T, object map[string]any, key string) string {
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

func wireBool(t *testing.T, object map[string]any, key string) bool {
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

func wireNumber(t *testing.T, object map[string]any, key string) int {
	t.Helper()
	raw, found := object[key]
	if !found {
		t.Fatalf("object carries no %q field: %+v", key, object)
	}
	number, ok := raw.(float64)
	if !ok {
		t.Fatalf("field %q = %T, want a number", key, raw)
	}
	return int(number)
}

func byName(t *testing.T, entries []map[string]any) map[string]map[string]any {
	t.Helper()
	indexed := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		indexed[wireString(t, entry, "name")] = entry
	}
	return indexed
}

func sortedNames(index map[string]map[string]any) []string {
	names := make([]string, 0, len(index))
	for name := range index {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
