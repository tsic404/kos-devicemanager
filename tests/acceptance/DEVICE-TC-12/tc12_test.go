// Package devicet12 verifies the device detail reached from the node list: a
// narrow-window read of a device with one missing layer and a stale fact keeps
// the layer marker and the staleness marker apart, each with its own observation
// time; an uncollected node stays listed and states that its collection is
// missing instead of passing as a node without devices; every hardware detail
// stays readable; and the page offers no repair, reassignment, re-collection or
// other hardware write entry (DEVICE-AC-8, DEVICE-TC-12).
package devicet12

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tsic404/kosd/pkg/extension"
	"github.com/tsic404/kosd/pkg/pages"
	"github.com/tsic404/kosd/pkg/write"

	"github.com/tsic404/kos-devicemanager/pkg/devicemanager"
	"github.com/tsic404/kos-devicemanager/tests/acceptance/harness"
)

// layerNames are the four layers as the wire names them (NODE-C-70).
var layerNames = []string{"present", "recognized", "driverReady", "published"}

var (
	// readAt is the moment the page is read.
	readAt = time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	// freshlyCollected is the collection time every fact object carries: the
	// projection is read inside KOSD-C-13's freshness bound, so no item is
	// marked projection-stale.
	freshlyCollected = readAt.Add(-30 * time.Second)
	// staleEntry is the record observation of the one stale device. It is
	// beyond NODE-C-37's bound while the fact object that carries it is fresh,
	// so fact staleness and projection staleness cannot stand in for each other.
	staleEntry = readAt.Add(-25 * time.Hour)
)

// fixture builds the node list the scenario starts from: a node whose nvme0
// misses the published layer and whose own record is stale beside a healthy
// disk, a node that was never collected, a node whose collection reported no
// device, and a healthy node with a GPU.
func fixture(t *testing.T) *harness.Cluster {
	t.Helper()
	missing := harness.Layers{Present: true, Recognized: true, DriverReady: true}
	cluster := harness.Start()
	cluster.Node(t, "node-missing")
	cluster.Collected(t, "node-missing", "node-agent", freshlyCollected,
		harness.Device{Name: "nvme0", Serial: "S-1", Model: "PM9A3", Kind: "disk",
			Layers: &missing, ObservedAt: &staleEntry},
		harness.Device{Name: "sdb", Serial: "S-2", Model: "PM9A3", Kind: "disk"})
	cluster.Node(t, "node-never")
	cluster.Node(t, "node-empty")
	cluster.Collected(t, "node-empty", "node-agent", freshlyCollected)
	cluster.Node(t, "node-healthy")
	cluster.Collected(t, "node-healthy", "node-agent", freshlyCollected,
		harness.Device{Name: "gpu0", Serial: "G-1", Model: "A100", Kind: "gpu"})
	return cluster
}

// readDevicePage opens the device page as a guest at readAt.
func readDevicePage(t *testing.T, cluster *harness.Cluster) pages.Page {
	t.Helper()
	now := func() time.Time { return readAt }
	assessment := harness.Install(t, harness.Component{Name: "kos-devicemanager", Declaration: devicemanager.Declaration()})
	service := harness.Shell(assessment, &devicemanager.Readings{Dynamic: cluster.Dynamic, Now: now}, now)
	page, failure := service.Read(context.Background(), harness.Session(write.RoleGuest), devicemanager.PageDevices)
	if failure != nil {
		t.Fatalf("read the device page: %v", failure)
	}
	return page
}

// TestNarrowDeviceDetail__KeepsLayerAndStalenessMarkersApart reads the device
// with one missing layer and a stale record: the alert names that device and
// that layer, the staleness item names that device and its own last observation,
// the device list still carries all four layers, and the projection observation
// stays separate from both record observations.
func TestNarrowDeviceDetail__KeepsLayerAndStalenessMarkersApart(t *testing.T) {
	page := readDevicePage(t, fixture(t))

	// The device list is the object-sourced projection whose observation is the
	// collection time its facts carry; it is not marked stale itself.
	list := itemOf(t, page, devicemanager.ItemDeviceList)
	if list.Source != extension.PageSourceObject {
		t.Fatalf("device list source = %q, want %q", list.Source, extension.PageSourceObject)
	}
	if list.ObservedAt == nil || !list.ObservedAt.Equal(freshlyCollected) {
		t.Fatalf("device list observed at %v, want the projection observation %v its facts carry", list.ObservedAt, freshlyCollected)
	}
	if list.Stale {
		t.Fatal("the device list is marked projection-stale while its facts are inside the freshness bound")
	}
	nodes := harness.ByName(t, harness.Entries(t, harness.Wire(t, list.Value), "nodes"))
	if len(nodes) != 4 {
		t.Fatalf("device list nodes = %v, want the complete node list beside the detail", sortedNames(nodes))
	}
	devices := harness.ByName(t, harness.Entries(t, nodes["node-missing"], "devices"))
	if len(devices) != 2 {
		t.Fatalf("node-missing devices = %v, want the missing-layer device and the healthy disk", sortedNames(devices))
	}

	// The detail keeps the four layers as independent values: only the missing
	// layer reads false, and the entry carries its own collection time.
	missing := devices["nvme0"]
	for _, layer := range layerNames {
		want := layer != "published"
		if got := harness.Bool(t, missing, layer); got != want {
			t.Fatalf("nvme0 layer %q = %v, want %v", layer, got, want)
		}
	}
	if got, want := harness.String(t, missing, "collectedAt"), staleEntry.UTC().Format(time.RFC3339); got != want {
		t.Fatalf("nvme0 collectedAt = %q, want its own record observation %q", got, want)
	}
	if _, found := missing["invalid"]; found {
		t.Fatalf("the stale device is presented with an invalid marker: %+v", missing)
	}
	healthy := devices["sdb"]
	for _, layer := range layerNames {
		if !harness.Bool(t, healthy, layer) {
			t.Fatalf("sdb layer %q is off beside the missing-layer device", layer)
		}
	}
	if got, want := harness.String(t, healthy, "collectedAt"), freshlyCollected.UTC().Format(time.RFC3339); got != want {
		t.Fatalf("sdb collectedAt = %q, want the fact collection time %q", got, want)
	}

	// The missing layer has its own marker: one alert naming that device and
	// that layer, without a cause or an action.
	alerts := itemOf(t, page, devicemanager.ItemLayerAlerts)
	if alerts.Source != extension.PageSourceComputed {
		t.Fatalf("alert item source = %q, want %q", alerts.Source, extension.PageSourceComputed)
	}
	if alerts.ObservedAt == nil || !alerts.ObservedAt.Equal(freshlyCollected) {
		t.Fatalf("alert item observed at %v, want the projection observation %v", alerts.ObservedAt, freshlyCollected)
	}
	if alerts.Entry != nil || alerts.Action != "" {
		t.Fatalf("the alert item carries a modification entry: %+v", alerts)
	}
	alertEntries := harness.Entries(t, harness.Wire(t, alerts.Value), "alerts")
	if len(alertEntries) != 1 {
		t.Fatalf("alerts = %+v, want only the published layer of nvme0", alertEntries)
	}
	alert := alertEntries[0]
	if got := harness.String(t, alert, "node") + "/" + harness.String(t, alert, "device") + "/" + harness.String(t, alert, "layer"); got != "node-missing/nvme0/published" {
		t.Fatalf("alert = %q, want the missing device and its own layer", got)
	}
	if keys := harness.Keys(alert); !harness.EqualStrings(keys, []string{"device", "layer", "node"}) {
		t.Fatalf("alert fields = %v, want the device and the layer only, without an inferred cause", keys)
	}

	// Staleness has its own marker: the same device with its own last
	// observation, which is not the projection observation the item carries.
	staleItem := itemOf(t, page, devicemanager.ItemFactStaleness)
	if staleItem.Source != extension.PageSourceComputed {
		t.Fatalf("fact staleness source = %q, want %q", staleItem.Source, extension.PageSourceComputed)
	}
	if staleItem.ObservedAt == nil || !staleItem.ObservedAt.Equal(freshlyCollected) {
		t.Fatalf("fact staleness observed at %v, want the projection observation %v", staleItem.ObservedAt, freshlyCollected)
	}
	if staleItem.Stale {
		t.Fatal("the fact staleness item is reported through the projection-stale flag instead of its own marker")
	}
	if staleItem.Entry != nil || staleItem.Action != "" {
		t.Fatalf("the fact staleness item carries a modification entry: %+v", staleItem)
	}
	staleDevices := harness.Entries(t, harness.Wire(t, staleItem.Value), "devices")
	if len(staleDevices) != 1 {
		t.Fatalf("stale devices = %+v, want only nvme0 beyond the bound", staleDevices)
	}
	stale := staleDevices[0]
	if got := harness.String(t, stale, "node") + "/" + harness.String(t, stale, "device"); got != "node-missing/nvme0" {
		t.Fatalf("stale device = %q, want the device whose record is beyond the bound", got)
	}
	if got, want := harness.String(t, stale, "lastObservedAt"), staleEntry.UTC().Format(time.RFC3339); got != want {
		t.Fatalf("stale device lastObservedAt = %q, want its own record observation %q", got, want)
	}
	if keys := harness.Keys(stale); !harness.EqualStrings(keys, []string{"device", "lastObservedAt", "node"}) {
		t.Fatalf("stale device fields = %v, want the device and its last observation only", keys)
	}
	if staleItem.ObservedAt.Equal(staleEntry) {
		t.Fatalf("the fact staleness item reports the record observation %v as the projection observation", staleEntry)
	}
	if harness.String(t, missing, "collectedAt") != harness.String(t, stale, "lastObservedAt") {
		t.Fatalf("the device detail collection time %q and the staleness last observation %q disagree on one record",
			harness.String(t, missing, "collectedAt"), harness.String(t, stale, "lastObservedAt"))
	}
}

// TestUncollectedNode__StaysListedAndHardwareDetailsRemainReadable returns to
// the node list and walks every hardware detail: the uncollected node states
// that its collection is missing and does not pass as a node without devices,
// the node whose collection reported no device says so separately, every
// observable node keeps its summary and counts, every device keeps its four
// layers and collection time, and no write entry appears anywhere.
func TestUncollectedNode__StaysListedAndHardwareDetailsRemainReadable(t *testing.T) {
	page := readDevicePage(t, fixture(t))

	for _, source := range []string{extension.PageSourceObject, extension.PageSourceComputed} {
		if !harness.Contains(page.Sources, source) {
			t.Fatalf("page sources = %v, want the %q source visible beside the others", page.Sources, source)
		}
	}

	list := itemOf(t, page, devicemanager.ItemDeviceList)
	nodes := harness.ByName(t, harness.Entries(t, harness.Wire(t, list.Value), "nodes"))
	if len(nodes) != 4 {
		t.Fatalf("device list nodes = %v, want every node", sortedNames(nodes))
	}

	// The uncollected node keeps its place and its own reason; the node whose
	// collection reported no device keeps a different one.
	never := nodes["node-never"]
	if devices := harness.Entries(t, never, "devices"); len(devices) != 0 {
		t.Fatalf("the uncollected node lists devices: %+v", devices)
	}
	if reason := harness.String(t, never, "emptyReason"); reason != devicemanager.NoDeviceFactsReason {
		t.Fatalf("uncollected node reason = %q, want the missing-collection reason %q", reason, devicemanager.NoDeviceFactsReason)
	}
	if reason := harness.String(t, nodes["node-empty"], "emptyReason"); reason != devicemanager.NoDevicesReason {
		t.Fatalf("reported-empty node reason = %q, want the reported-no-device reason %q", reason, devicemanager.NoDevicesReason)
	}

	// The node summary keeps every node: the uncollected one is unobservable
	// with a reason and no hardware, while the detail nodes stay observable.
	summaryItem := itemOf(t, page, devicemanager.ItemNodeSummary)
	if summaryItem.Source != extension.PageSourceObject {
		t.Fatalf("node summary source = %q, want %q", summaryItem.Source, extension.PageSourceObject)
	}
	if summaryItem.ObservedAt == nil || !summaryItem.ObservedAt.Equal(freshlyCollected) {
		t.Fatalf("node summary observed at %v, want the projection observation %v", summaryItem.ObservedAt, freshlyCollected)
	}
	summaries := harness.ByName(t, harness.Entries(t, harness.Wire(t, summaryItem.Value), "nodes"))
	if len(summaries) != 4 {
		t.Fatalf("node summaries = %v, want every node", sortedNames(summaries))
	}
	silent := summaries["node-never"]
	if harness.Bool(t, silent, "observable") {
		t.Fatalf("the uncollected node carries a normal summary: %+v", silent)
	}
	if reason := harness.String(t, silent, "reason"); reason != devicemanager.NoFactsReason {
		t.Fatalf("uncollected summary reason = %q, want %q", reason, devicemanager.NoFactsReason)
	}
	if hardware, found := silent["hardware"]; found && hardware != nil {
		t.Fatalf("the uncollected node carries a hardware summary: %+v", hardware)
	}

	// The detail node's hardware summary counts both devices even though one
	// misses a layer and one record is stale.
	detail := summaries["node-missing"]
	if !harness.Bool(t, detail, "observable") {
		t.Fatalf("the collected node is unobservable: %+v", detail)
	}
	if got, want := harness.String(t, detail, "collectedAt"), freshlyCollected.UTC().Format(time.RFC3339); got != want {
		t.Fatalf("node-missing collectedAt = %q, want the fact collection time %q", got, want)
	}
	hardware := harness.Object(t, detail, "hardware")
	if count := number(t, hardware, "deviceCount"); count != 2 {
		t.Fatalf("node-missing deviceCount = %d, want both devices", count)
	}
	kinds := harness.Entries(t, hardware, "devices")
	if len(kinds) != 1 {
		t.Fatalf("node-missing hardware groups = %+v, want the one disk model", kinds)
	}
	if got := harness.String(t, kinds[0], "kind") + "/" + harness.String(t, kinds[0], "model"); got != "disk/PM9A3" {
		t.Fatalf("node-missing hardware group = %q, want disk/PM9A3", got)
	}
	if count := number(t, kinds[0], "count"); count != 2 {
		t.Fatalf("node-missing disk count = %d, want both devices", count)
	}

	// Every device stays readable: four independent layers and the entry's
	// collection time, on a GPU as on a disk.
	devices := 0
	for name, node := range nodes {
		for _, device := range harness.Entries(t, node, "devices") {
			devices++
			for _, layer := range layerNames {
				harness.Bool(t, device, layer)
			}
			if collected := harness.String(t, device, "collectedAt"); collected == "" {
				t.Fatalf("%s device %v carries no collection time", name, device["name"])
			}
		}
	}
	if devices != 3 {
		t.Fatalf("the page lists %d devices, want the two collected devices of node-missing and the GPU", devices)
	}

	assertNoWriteSurface(t, page)
}

// itemOf returns one rendered item of a page.
func itemOf(t *testing.T, page pages.Page, id string) pages.Item {
	t.Helper()
	item, found := harness.ItemOf(page, id)
	if !found {
		t.Fatalf("page carries no %q item: %+v", id, page.Items)
	}
	return item
}

// sortedNames lists the identities of an index, ordered by identity.
func sortedNames(index map[string]map[string]any) []string {
	names := make([]string, 0, len(index))
	for name := range index {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// number reads one integer field of a decoded object.
func number(t *testing.T, object map[string]any, key string) int {
	t.Helper()
	raw, found := object[key]
	if !found {
		t.Fatalf("object carries no %q field: %+v", key, object)
	}
	value, isNumber := raw.(float64)
	if !isNumber {
		t.Fatalf("field %q = %T, want a number", key, raw)
	}
	return int(value)
}

// assertNoWriteSurface checks the narrow-window detail as the browser receives
// it: the page states the read-only reason, offers no action, no item carries an
// action or entry, and no hardware write entry appears at any depth
// (DEVICE-C-7, DEVICE-AC-8).
func assertNoWriteSurface(t *testing.T, page pages.Page) {
	t.Helper()
	if !page.ReadOnly || strings.TrimSpace(page.ReadOnlyReason) == "" {
		t.Fatalf("page does not state the read-only reason: readOnly=%v reason=%q", page.ReadOnly, page.ReadOnlyReason)
	}
	if len(page.Actions) != 0 {
		t.Fatalf("the read-only page offers actions: %+v", page.Actions)
	}
	for _, item := range page.Items {
		if item.Action != "" || item.Entry != nil {
			t.Fatalf("item %q carries a modification entry: action=%q entry=%+v", item.ID, item.Action, item.Entry)
		}
	}

	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("encode the device page: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode the device page: %v", err)
	}
	walkForWriteSurface(t, decoded, "page")
	for _, forbidden := range []string{"电源", "BIOS", "RAID", "风扇", "释放", "改派", "重新采集", "修复"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("the device page carries the forbidden entry %q", forbidden)
		}
	}
}

// walkForWriteSurface checks one decoded page node and every child. Any action
// list, action identity or modification entry at any depth is a write surface
// the read-only page must not carry.
func walkForWriteSurface(t *testing.T, value any, path string) {
	t.Helper()
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			switch key {
			case "actions":
				list, ok := child.([]any)
				if !ok || len(list) != 0 {
					t.Fatalf("%s.%s carries page actions: %+v", path, key, child)
				}
			case "action":
				if child != nil && child != "" {
					t.Fatalf("%s.%s carries a modification action: %+v", path, key, child)
				}
			case "entry":
				if child != nil {
					t.Fatalf("%s.%s carries a modification entry: %+v", path, key, child)
				}
			}
			walkForWriteSurface(t, child, path+"."+key)
		}
	case []any:
		for index, child := range node {
			walkForWriteSurface(t, child, path+"["+strconv.Itoa(index)+"]")
		}
	}
}
