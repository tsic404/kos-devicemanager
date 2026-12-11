package devicemanager

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	"github.com/tsic404/kosd/api/v1beta1"
	"github.com/tsic404/kosd/pkg/controlplane"
	"github.com/tsic404/kosd/pkg/extension"
)

// TestRead__ReturnsEachDeclaredItemWithItsObservationTime reads every item the
// device page declares: each one resolves a value, states the source type it
// declares and carries the collection time its facts state (DEVICE-C-1,
// DEVICE-TC-1, KOSD-C-53).
func TestRead__ReturnsEachDeclaredItemWithItsObservationTime(t *testing.T) {
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster.collected(t, "node-a", &collected,
		testDevice{Name: "gpu0", Serial: "g0", Model: "A100", Kind: "gpu"})

	page := DevicesPage()
	if !page.ReadOnly || page.ReadOnlyReason == "" {
		t.Fatalf("the device page does not state why it is read-only: readOnly=%v reason=%q", page.ReadOnly, page.ReadOnlyReason)
	}
	if len(page.Actions) != 0 {
		t.Fatalf("a read-only page offers actions: %+v", page.Actions)
	}
	declared := map[string]string{
		ItemNodeSummary:   extension.PageSourceObject,
		ItemDeviceList:    extension.PageSourceObject,
		ItemLayerAlerts:   extension.PageSourceComputed,
		ItemFactStaleness: extension.PageSourceComputed,
	}
	if len(page.Items) != len(declared) {
		t.Fatalf("page items = %+v, want the %d declared items", page.Items, len(declared))
	}
	now := collected.Add(30 * time.Second)
	for _, item := range page.Items {
		source, known := declared[item.ID]
		if !known {
			t.Fatalf("the page carries an undeclared item %q", item.ID)
		}
		if item.Source != source {
			t.Fatalf("item %q source = %q, want %q", item.ID, item.Source, source)
		}
		if item.Reference != Identifier+"/"+item.ID {
			t.Fatalf("item %q reference = %q, want the product item reference", item.ID, item.Reference)
		}
		if item.Label == "" {
			t.Fatalf("item %q carries no label", item.ID)
		}
		reading, failure := cluster.readings(now).Read(context.Background(), guestSession(), item)
		if failure != nil {
			t.Fatalf("read item %q: %+v", item.ID, failure)
		}
		value, observedAt := reading.Value, reading.ObservedAt
		if value == nil {
			t.Fatalf("item %q resolved no value", item.ID)
		}
		if !observedAt.Equal(collected) {
			t.Fatalf("item %q observed at %v, want the collection time %v the object carries", item.ID, observedAt, collected)
		}
	}
}

// TestRead__RefusesAnUndeclaredItem checks that an item identity the product
// does not declare is answered as a missing capability instead of a value
// (KOSD-C-53).
func TestRead__RefusesAnUndeclaredItem(t *testing.T) {
	cluster := newTestCluster()
	reading, failure := cluster.readings(time.Now()).Read(
		context.Background(), guestSession(), extension.PageItem{ID: "not-declared"})
	if failure == nil {
		t.Fatalf("an undeclared item resolved value %+v at %v", reading.Value, reading.ObservedAt)
	}
	value, observedAt := reading.Value, reading.ObservedAt
	if failure.Code != controlplane.CodeCapabilityMissing || failure.Stage != controlplane.StageCapability {
		t.Fatalf("undeclared item failure = %+v, want %s at %s", failure, controlplane.CodeCapabilityMissing, controlplane.StageCapability)
	}
	if value != nil || !observedAt.IsZero() {
		t.Fatalf("undeclared item returned value %+v observed at %v", value, observedAt)
	}
}

// TestRead__ObservesTheOldestInputTime checks that every item reports the least
// fresh input it rests on, and the read clock only when it rests on no fact
// (DEVICE-C-1, KOSD-C-13).
func TestRead__ObservesTheOldestInputTime(t *testing.T) {
	older := time.Date(2026, 3, 1, 11, 0, 0, 0, time.UTC)
	newer := older.Add(30 * time.Minute)
	now := newer.Add(time.Minute)
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.node(t, "node-b")
	cluster.collected(t, "node-a", &older, testDevice{Name: "sda", Serial: "S-1", Kind: "disk"})
	cluster.collected(t, "node-b", &newer, testDevice{Name: "sdb", Serial: "S-2", Kind: "disk"})

	for _, id := range []string{ItemNodeSummary, ItemDeviceList, ItemLayerAlerts, ItemFactStaleness} {
		_, observedAt := cluster.read(t, now, id)
		if !observedAt.Equal(older) {
			t.Fatalf("item %q observed at %v, want the oldest input %v", id, observedAt, older)
		}
	}

	empty := newTestCluster()
	empty.node(t, "node-a")
	_, observedAt := empty.read(t, now, ItemNodeSummary)
	if !observedAt.Equal(now) {
		t.Fatalf("a summary resting on no fact observed at %v, want the read clock %v", observedAt, now)
	}
}

// TestRead__PropagatesAClusterReadFailure checks that a failed node read is
// returned as a control-plane failure instead of an empty page (KOSD-C-12).
func TestRead__PropagatesAClusterReadFailure(t *testing.T) {
	cluster := newTestCluster()
	cluster.dynamic.PrependReactor("list", "nodes",
		func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("apiserver unavailable")
		})

	reading, failure := cluster.readings(time.Now()).Read(
		context.Background(), guestSession(), extension.PageItem{ID: ItemNodeSummary})
	if failure == nil {
		t.Fatalf("a failed cluster read resolved value %+v", reading.Value)
	}
	value, observedAt := reading.Value, reading.ObservedAt
	if failure.Code != controlplane.CodeClusterUnavailable || failure.Stage != controlplane.StageRead {
		t.Fatalf("read failure = %+v, want %s at %s", failure, controlplane.CodeClusterUnavailable, controlplane.StageRead)
	}
	if value != nil || !observedAt.IsZero() {
		t.Fatalf("a failed read returned value %+v observed at %v", value, observedAt)
	}
}

// TestRead__RefusesAFactObjectItCannotDecode checks that a malformed stored
// object is a read failure, not a silently empty device view (KOSD-C-12).
func TestRead__RefusesAFactObjectItCannotDecode(t *testing.T) {
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	malformed := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": v1beta1.GroupVersion.String(),
		"kind":       "NodeDevice",
		"metadata":   map[string]any{"name": "node-a"},
		"spec":       map[string]any{"node": "node-a", "collector": "node-agent", "devices": "broken"},
	}}
	if _, err := cluster.dynamic.Resource(testFactsResource).Create(context.Background(), malformed, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create malformed device facts: %v", err)
	}

	_, failure := cluster.readings(time.Now()).Read(
		context.Background(), guestSession(), extension.PageItem{ID: ItemNodeSummary})
	if failure == nil {
		t.Fatal("a fact object that cannot decode was read as an empty page")
	}
	if failure.Code != controlplane.CodeInternal || failure.Stage != controlplane.StageRead {
		t.Fatalf("decode failure = %+v, want %s at %s", failure, controlplane.CodeInternal, controlplane.StageRead)
	}
}

// TestNodeSummary__KeepsUncollectedNodesAndMarksThemUnobservable checks that a
// node whose collection is missing stays listed, marked unobservable with a
// reason and without invented hardware (DEVICE-C-2, DEVICE-TC-3).
func TestNodeSummary__KeepsUncollectedNodesAndMarksThemUnobservable(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster := newTestCluster()
	cluster.node(t, "node-ready")
	cluster.node(t, "node-silent")
	cluster.collected(t, "node-ready", &collected,
		testDevice{Name: "gpu0", Serial: "g0", Model: "A100", Kind: "gpu"},
		testDevice{Name: "gpu1", Serial: "g1", Model: "A100", Kind: "gpu"})

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemNodeSummary)
	rows := summariesOf(t, value)
	if len(rows) != 2 {
		t.Fatalf("summaries = %+v, want both nodes", rows)
	}
	if rows[0].Name != "node-ready" || rows[1].Name != "node-silent" {
		t.Fatalf("summary order = %q, %q, want identity order", rows[0].Name, rows[1].Name)
	}
	ready := rows[0]
	if !ready.IsObservable || ready.CollectedAt != collected.Format(time.RFC3339) {
		t.Fatalf("collected node summary = %+v, want observable at %v", ready, collected)
	}
	if ready.Hardware == nil || ready.Hardware.DeviceCount != 2 {
		t.Fatalf("collected node hardware = %+v, want two devices", ready.Hardware)
	}
	if ready.Reason != "" {
		t.Fatalf("an observable summary carries a reason: %q", ready.Reason)
	}
	silent := rows[1]
	if silent.IsObservable {
		t.Fatalf("the node without collection is observable: %+v", silent)
	}
	if silent.Reason != NoFactsReason {
		t.Fatalf("uncollected node reason = %q, want %q", silent.Reason, NoFactsReason)
	}
	if silent.CollectedAt != "" || silent.Hardware != nil {
		t.Fatalf("an unobservable summary invents collected data: %+v", silent)
	}
}

// TestNodeSummary__MarksAFactWithoutACollectionTimeUnobservable checks that a
// fact object carrying no collection time yields an unobservable summary with
// its reason instead of a summary without hardware but marked observable
// (DEVICE-C-2).
func TestNodeSummary__MarksAFactWithoutACollectionTimeUnobservable(t *testing.T) {
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.collected(t, "node-a", nil, testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk"})

	value, _ := cluster.read(t, time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), ItemNodeSummary)
	rows := summariesOf(t, value)
	if len(rows) != 1 {
		t.Fatalf("summaries = %+v, want the one node", rows)
	}
	row := rows[0]
	if row.IsObservable {
		t.Fatalf("a fact without a collection time is observable: %+v", row)
	}
	if !strings.Contains(row.Reason, "采集时间") {
		t.Fatalf("the unobservable summary reason = %q, want the missing collection time named", row.Reason)
	}
	if row.CollectedAt != "" || row.Hardware != nil {
		t.Fatalf("a fact without a collection time invented summary data: %+v", row)
	}
}

// TestNodeSummary__GroupsHardwareByKindAndModel checks the hardware overview
// counts every collected device, grouped in a stable order, and an empty fact
// reports zero devices rather than no summary (DEVICE-C-2).
func TestNodeSummary__GroupsHardwareByKindAndModel(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.node(t, "node-empty")
	cluster.collected(t, "node-a", &collected,
		testDevice{Name: "d0", Serial: "0", Model: "", Kind: ""},
		testDevice{Name: "d1", Serial: "1", Model: "EVO", Kind: "disk"},
		testDevice{Name: "d2", Serial: "2", Model: "PM9A3", Kind: "disk"},
		testDevice{Name: "d3", Serial: "3", Model: "PM9A3", Kind: "disk"},
		testDevice{Name: "g0", Serial: "4", Model: "A100", Kind: "gpu"},
		testDevice{Name: "g1", Serial: "5", Model: "A100", Kind: "gpu"},
	)
	cluster.collected(t, "node-empty", &collected)

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemNodeSummary)
	rows := summariesOf(t, value)
	if len(rows) != 2 {
		t.Fatalf("summaries = %+v, want both nodes", rows)
	}
	hardware := rows[0].Hardware
	if hardware == nil || hardware.DeviceCount != 6 {
		t.Fatalf("hardware summary = %+v, want six collected devices", hardware)
	}
	want := []deviceKindSummary{
		{Kind: "", Model: "", Count: 1},
		{Kind: "disk", Model: "EVO", Count: 1},
		{Kind: "disk", Model: "PM9A3", Count: 2},
		{Kind: "gpu", Model: "A100", Count: 2},
	}
	if len(hardware.Devices) != len(want) {
		t.Fatalf("hardware groups = %+v, want %+v", hardware.Devices, want)
	}
	for index, group := range want {
		if hardware.Devices[index] != group {
			t.Fatalf("hardware group %d = %+v, want %+v", index, hardware.Devices[index], group)
		}
	}
	empty := rows[1].Hardware
	if empty == nil || empty.DeviceCount != 0 || len(empty.Devices) != 0 {
		t.Fatalf("empty fact hardware = %+v, want a zero-device summary", empty)
	}
}

// TestNodeSummary__KeepsAnInvalidFactOutOfTheSummary checks that a fact object
// the validator marked invalid yields no normal summary (DEVICE-C-6).
func TestNodeSummary__KeepsAnInvalidFactOutOfTheSummary(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster := newTestCluster()
	cluster.node(t, "node-bad")
	cluster.collected(t, "node-bad", &collected, testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk"})
	cluster.markInvalid(t, "node-bad")

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemNodeSummary)
	rows := summariesOf(t, value)
	if len(rows) != 1 {
		t.Fatalf("summaries = %+v, want the one node", rows)
	}
	if rows[0].IsObservable {
		t.Fatalf("an invalid fact carries a normal summary: %+v", rows[0])
	}
	if rows[0].Reason != InvalidFactReason {
		t.Fatalf("invalid fact reason = %q, want %q", rows[0].Reason, InvalidFactReason)
	}
	if rows[0].Hardware != nil {
		t.Fatalf("an invalid fact carries hardware: %+v", rows[0].Hardware)
	}
}

// TestDeviceDetail__KeepsLayerAndStalenessMarkersApart checks the device detail
// reached from the node list: the missing layer, its own record observation and
// the fact staleness marker stay separate, and the projection observation of
// each item is not the stale record's time (DEVICE-AC-8, DEVICE-TC-12).
func TestDeviceDetail__KeepsLayerAndStalenessMarkersApart(t *testing.T) {
	cluster, readAt, fresh, staleEntry := detailFixture(t)

	listValue, listObserved := cluster.read(t, readAt, ItemDeviceList)
	if !listObserved.Equal(fresh) {
		t.Fatalf("device list observed at %v, want the fact collection time %v", listObserved, fresh)
	}
	list := deviceListOf(t, listValue)
	nodeMissing, found := nodeDevicesNamed(list.Nodes, "node-missing")
	if !found {
		t.Fatalf("device list nodes = %+v, want node-missing", list.Nodes)
	}
	devices := map[string]deviceEntry{}
	for _, entry := range nodeMissing.Devices {
		devices[entry.Name] = entry
	}
	missing := devices["nvme0"]
	if !missing.Present || !missing.Recognized || !missing.DriverReady || missing.Published {
		t.Fatalf("nvme0 layers = %+v, want only published missing", missing)
	}
	if missing.CollectedAt != staleEntry.UTC().Format(time.RFC3339) {
		t.Fatalf("nvme0 collectedAt = %q, want its own record observation %q", missing.CollectedAt, staleEntry.UTC().Format(time.RFC3339))
	}
	healthy := devices["sdb"]
	if !healthy.Present || !healthy.Recognized || !healthy.DriverReady || !healthy.Published {
		t.Fatalf("sdb layers = %+v, want every layer readable beside the missing layer", healthy)
	}
	if healthy.CollectedAt != fresh.UTC().Format(time.RFC3339) {
		t.Fatalf("sdb collectedAt = %q, want the fact collection time %q", healthy.CollectedAt, fresh.UTC().Format(time.RFC3339))
	}

	alertValue, alertObserved := cluster.read(t, readAt, ItemLayerAlerts)
	if !alertObserved.Equal(fresh) {
		t.Fatalf("alert item observed at %v, want %v", alertObserved, fresh)
	}
	alerts := alertsOf(t, alertValue)
	if len(alerts) != 1 {
		t.Fatalf("alerts = %+v, want only the published layer of nvme0", alerts)
	}
	if alerts[0] != (layerAlert{Node: "node-missing", Device: "nvme0", Layer: "published"}) {
		t.Fatalf("alert = %+v, want the missing device and its own layer", alerts[0])
	}

	staleValue, staleObserved := cluster.read(t, readAt, ItemFactStaleness)
	if !staleObserved.Equal(fresh) {
		t.Fatalf("fact staleness observed at %v, want %v", staleObserved, fresh)
	}
	stale := staleOf(t, staleValue)
	if len(stale) != 1 {
		t.Fatalf("stale devices = %+v, want only nvme0 beyond the bound", stale)
	}
	if stale[0].Node != "node-missing" || stale[0].Device != "nvme0" {
		t.Fatalf("stale device = %+v, want node-missing/nvme0", stale[0])
	}
	if stale[0].LastObservedAt != staleEntry.UTC().Format(time.RFC3339) {
		t.Fatalf("lastObservedAt = %q, want the record's own %q", stale[0].LastObservedAt, staleEntry.UTC().Format(time.RFC3339))
	}
	if staleObserved.Equal(staleEntry) {
		t.Fatalf("the fact staleness item reports the record observation %v as the projection observation", staleEntry)
	}
}

// TestUncollectedNode__StaysListedWithTheMissingCollectionReason checks the
// node list behind the detail: an uncollected node and a node whose collection
// reported no device keep distinct reasons, the collected node's hardware
// summary counts its devices, and every device keeps its own collection time
// (DEVICE-AC-8, DEVICE-TC-12).
func TestUncollectedNode__StaysListedWithTheMissingCollectionReason(t *testing.T) {
	cluster, readAt, fresh, _ := detailFixture(t)

	listValue, _ := cluster.read(t, readAt, ItemDeviceList)
	list := deviceListOf(t, listValue)
	if len(list.Nodes) != 4 {
		t.Fatalf("device list nodes = %+v, want every node", list.Nodes)
	}
	never, found := nodeDevicesNamed(list.Nodes, "node-never")
	if !found {
		t.Fatalf("device list nodes = %+v, want node-never", list.Nodes)
	}
	if len(never.Devices) != 0 || never.EmptyReason != NoDeviceFactsReason {
		t.Fatalf("uncollected node = %+v, want no devices and %q", never, NoDeviceFactsReason)
	}
	empty, found := nodeDevicesNamed(list.Nodes, "node-empty")
	if !found {
		t.Fatalf("device list nodes = %+v, want node-empty", list.Nodes)
	}
	if len(empty.Devices) != 0 || empty.EmptyReason != NoDevicesReason {
		t.Fatalf("reported-empty node = %+v, want no devices and %q", empty, NoDevicesReason)
	}

	summaryValue, summaryObserved := cluster.read(t, readAt, ItemNodeSummary)
	if !summaryObserved.Equal(fresh) {
		t.Fatalf("node summary observed at %v, want %v", summaryObserved, fresh)
	}
	rows := summariesOf(t, summaryValue)
	if len(rows) != 4 {
		t.Fatalf("summaries = %+v, want every node", rows)
	}
	summaries := map[string]nodeSummary{}
	for _, row := range rows {
		summaries[row.Name] = row
	}
	silent := summaries["node-never"]
	if silent.IsObservable || silent.Reason != NoFactsReason || silent.Hardware != nil {
		t.Fatalf("uncollected summary = %+v, want unobservable with %q and no hardware", silent, NoFactsReason)
	}
	detail := summaries["node-missing"]
	if !detail.IsObservable || detail.CollectedAt != fresh.UTC().Format(time.RFC3339) {
		t.Fatalf("collected summary = %+v, want observable at %v", detail, fresh)
	}
	if detail.Hardware == nil || detail.Hardware.DeviceCount != 2 {
		t.Fatalf("collected hardware = %+v, want both devices", detail.Hardware)
	}
	if len(detail.Hardware.Devices) != 1 || detail.Hardware.Devices[0] != (deviceKindSummary{Kind: "disk", Model: "PM9A3", Count: 2}) {
		t.Fatalf("hardware groups = %+v, want one disk model counted twice", detail.Hardware.Devices)
	}

	devices := 0
	for _, node := range list.Nodes {
		for _, device := range node.Devices {
			devices++
			if device.CollectedAt == "" {
				t.Fatalf("%s device %q carries no collection time", node.Name, device.Name)
			}
		}
	}
	if devices != 3 {
		t.Fatalf("the list carries %d devices, want the two devices of node-missing and the GPU", devices)
	}
}

// detailFixture builds the nodes the detail cases read: one node with a missing
// layer and a stale record beside a healthy disk, one uncollected node, one
// node whose collection reported no device, and one healthy node with a GPU.
func detailFixture(t *testing.T) (*testCluster, time.Time, time.Time, time.Time) {
	t.Helper()
	readAt := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	fresh := readAt.Add(-30 * time.Second)
	staleEntry := readAt.Add(-25 * time.Hour)
	missing := testLayers{Present: true, Recognized: true, DriverReady: true}

	cluster := newTestCluster()
	cluster.node(t, "node-missing")
	cluster.collected(t, "node-missing", &fresh,
		testDevice{Name: "nvme0", Serial: "S-1", Model: "PM9A3", Kind: "disk", Layers: &missing, ObservedAt: &staleEntry},
		testDevice{Name: "sdb", Serial: "S-2", Model: "PM9A3", Kind: "disk"})
	cluster.node(t, "node-never")
	cluster.node(t, "node-empty")
	cluster.collected(t, "node-empty", &fresh)
	cluster.node(t, "node-healthy")
	cluster.collected(t, "node-healthy", &fresh,
		testDevice{Name: "gpu0", Serial: "G-1", Model: "A100", Kind: "gpu"})
	return cluster, readAt, fresh, staleEntry
}

func nodeDevicesNamed(nodes []nodeDevices, name string) (nodeDevices, bool) {
	for _, node := range nodes {
		if node.Name == name {
			return node, true
		}
	}
	return nodeDevices{}, false
}
