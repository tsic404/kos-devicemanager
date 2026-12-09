package devicemanager

import (
	"sort"
	"testing"
	"time"
)

var deviceLayers = []string{"present", "recognized", "driverReady", "published"}

// TestDeviceList__ShowsEachLayerIndependently turns one layer off at a time:
// only that layer reads false, the other three and the occupancy stay readable,
// and no merged health field stands in for the four layers (DEVICE-AC-3,
// DEVICE-TC-4).
func TestDeviceList__ShowsEachLayerIndependently(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	deviceCollected := collected.Add(-5 * time.Minute)
	for _, missing := range deviceLayers {
		t.Run(missing, func(t *testing.T) {
			layers := testLayers{Present: true, Recognized: true, DriverReady: true, Published: true}
			layerOff(missing, &layers)

			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.collected(t, "node-a", &collected, testDevice{
				Name: "nvme0", Serial: "S-1", Model: "PM9A3", Kind: "disk",
				Layers:     &layers,
				Occupancy:  &testOccupancy{Source: "kos-storage", Reference: "pool-a"},
				ObservedAt: &deviceCollected,
			})

			value, observedAt := cluster.read(t, collected.Add(30*time.Second), ItemDeviceList)
			if !observedAt.Equal(collected) {
				t.Fatalf("device list observed at %v, want the fact collection time %v", observedAt, collected)
			}
			nodes := wireEntries(t, wire(t, value), "nodes")
			if len(nodes) != 1 {
				t.Fatalf("nodes = %+v, want the one node", nodes)
			}
			devices := wireEntries(t, nodes[0], "devices")
			if len(devices) != 1 {
				t.Fatalf("devices = %+v, want the one device", devices)
			}
			device := devices[0]
			if got := wireString(t, device, "name"); got != "nvme0" {
				t.Fatalf("device identity = %q, want nvme0", got)
			}
			if got := wireString(t, device, "collectedAt"); got != deviceCollected.UTC().Format(time.RFC3339) {
				t.Fatalf("device collection time = %q, want the record's own %q", got, deviceCollected.UTC().Format(time.RFC3339))
			}
			for _, layer := range deviceLayers {
				if got, want := wireBool(t, device, layer), layer != missing; got != want {
					t.Fatalf("layer %q = %v with only %q missing, want %v", layer, got, missing, want)
				}
			}
			occupancy := wireObject(t, device, "occupancy")
			if got := wireString(t, occupancy, "source"); got != "kos-storage" {
				t.Fatalf("occupancy source = %q, want kos-storage while a layer is missing", got)
			}
			if got := wireString(t, occupancy, "reference"); got != "pool-a" {
				t.Fatalf("occupancy reference = %q, want pool-a while a layer is missing", got)
			}
			for _, merged := range []string{"health", "healthy", "status", "state"} {
				if _, found := device[merged]; found {
					t.Fatalf("device entry carries a merged %q field: %+v", merged, device)
				}
			}
		})
	}
}

// TestDeviceList__KeepsTheNewestRecordOfASerial states one serial number twice:
// the list carries the newest record only, and keeps the devices whose records
// name another serial number or none (DEVICE-AC-3, NODE-C-70).
func TestDeviceList__KeepsTheNewestRecordOfASerial(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	older := collected.Add(-2 * time.Hour)
	newer := collected.Add(-time.Minute)
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.collected(t, "node-a", &collected,
		testDevice{Name: "sda-silent", Serial: "S-9", Model: "PM9A3", Kind: "disk",
			Layers: &testLayers{}, ObservedAt: &older},
		testDevice{Name: "sda", Serial: "S-9", Model: "PM9A3", Kind: "disk",
			Layers:     &testLayers{Present: true, Recognized: true, DriverReady: true, Published: true},
			ObservedAt: &newer},
		testDevice{Name: "sdb", Serial: "S-10", Model: "PM9A3", Kind: "disk", ObservedAt: &newer},
		testDevice{Name: "sdc", Model: "PM9A3", Kind: "disk", ObservedAt: &newer},
		testDevice{Name: "sdd", Model: "PM9A3", Kind: "disk", ObservedAt: &newer},
	)

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemDeviceList)
	nodes := wireEntries(t, wire(t, value), "nodes")
	if len(nodes) != 1 {
		t.Fatalf("nodes = %+v, want the one node", nodes)
	}
	devices := byName(t, wireEntries(t, nodes[0], "devices"))
	if len(devices) != 4 {
		t.Fatalf("devices = %v, want the newest record of the duplicated serial and the three other devices", sortedKeys(devices))
	}
	newest, found := devices["sda"]
	if !found {
		t.Fatalf("devices = %v, want the newest record of serial S-9", sortedKeys(devices))
	}
	if got := wireString(t, newest, "collectedAt"); got != newer.UTC().Format(time.RFC3339) {
		t.Fatalf("kept record collected at %q, want the newest %q", got, newer.UTC().Format(time.RFC3339))
	}
	for _, layer := range deviceLayers {
		if !wireBool(t, newest, layer) {
			t.Fatalf("kept record layer %q = false, want the newest record and its four layers", layer)
		}
	}
	for _, name := range []string{"sdb", "sdc", "sdd"} {
		if _, found := devices[name]; !found {
			t.Fatalf("devices = %v, want %s kept as its own device", sortedKeys(devices), name)
		}
	}
}

// TestDeviceList__StatesTheEmptyReasonOfANode checks the three empty states
// stay distinct: no fact object, a collection that reported no device, and a
// fact object the validator marked invalid (DEVICE-AC-3, DEVICE-C-3,
// DEVICE-C-6).
func TestDeviceList__StatesTheEmptyReasonOfANode(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster := newTestCluster()
	cluster.node(t, "node-no-device")
	cluster.node(t, "node-silent")
	cluster.node(t, "node-bad")
	cluster.collected(t, "node-no-device", &collected)
	cluster.collected(t, "node-bad", &collected, testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk"})
	cluster.markInvalid(t, "node-bad")

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemDeviceList)
	list := deviceListOf(t, value)
	if len(list.Nodes) != 3 {
		t.Fatalf("nodes = %+v, want the three nodes", list.Nodes)
	}
	assertEmptyNode(t, list, "node-no-device", NoDevicesReason)
	assertEmptyNode(t, list, "node-silent", NoDeviceFactsReason)
	bad, found := nodeDevicesNamed(list.Nodes, "node-bad")
	if !found {
		t.Fatalf("nodes = %+v, want node-bad", list.Nodes)
	}
	if !bad.Invalid || bad.EmptyReason != InvalidFactReason || len(bad.Devices) != 0 {
		t.Fatalf("invalid node = %+v, want invalid with %q and no devices", bad, InvalidFactReason)
	}
}

// TestDeviceList__ShowsAcceleratorsLikeOtherDevices checks that a GPU carries
// the same four layers and field shape as an ordinary device (DEVICE-AC-3,
// DEVICE-TC-5).
func TestDeviceList__ShowsAcceleratorsLikeOtherDevices(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster := newTestCluster()
	cluster.node(t, "node-gpu")
	cluster.collected(t, "node-gpu", &collected,
		testDevice{Name: "gpu0", Serial: "G-1", Model: "A100", Kind: "gpu"},
		testDevice{Name: "sda", Serial: "S-1", Model: "PM9A3", Kind: "disk"},
	)

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemDeviceList)
	nodes := wireEntries(t, wire(t, value), "nodes")
	devices := byName(t, wireEntries(t, nodes[0], "devices"))
	accelerator, found := devices["gpu0"]
	if !found {
		t.Fatalf("devices = %v, want gpu0", sortedKeys(devices))
	}
	disk := devices["sda"]
	if got := wireString(t, accelerator, "kind"); got != "gpu" {
		t.Fatalf("accelerator kind = %q, want gpu", got)
	}
	if got := wireString(t, disk, "kind"); got != "disk" {
		t.Fatalf("ordinary device kind = %q, want disk", got)
	}
	if acceleratorFields, diskFields := sortedWireKeys(accelerator), sortedWireKeys(disk); !equalStrings(acceleratorFields, diskFields) {
		t.Fatalf("accelerator fields = %v, ordinary device fields = %v, want the same shape", acceleratorFields, diskFields)
	}
	for _, layer := range deviceLayers {
		if !wireBool(t, accelerator, layer) {
			t.Fatalf("accelerator layer %q = false, want the layer shown like any other device", layer)
		}
	}
}

// TestDeviceList__ShowsOccupancySourceAndReference checks that an occupied
// device names its holding system, a reported object appears, an unreported one
// is not invented, and a free device is marked free explicitly (DEVICE-AC-4,
// DEVICE-TC-6).
func TestDeviceList__ShowsOccupancySourceAndReference(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.collected(t, "node-a", &collected,
		testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk",
			Occupancy: &testOccupancy{Source: "kos-storage", Reference: "pool-a"}},
		testDevice{Name: "sdb", Serial: "S-2", Kind: "disk",
			Occupancy: &testOccupancy{Source: "kos-network"}},
		testDevice{Name: "sdc", Serial: "S-3", Kind: "disk"},
	)

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemDeviceList)
	nodes := wireEntries(t, wire(t, value), "nodes")
	devices := byName(t, wireEntries(t, nodes[0], "devices"))

	held := wireObject(t, devices["nvme0"], "occupancy")
	if got := wireString(t, held, "state"); got != "occupied" {
		t.Fatalf("held device state = %q, want occupied", got)
	}
	if got := wireString(t, held, "source"); got != "kos-storage" {
		t.Fatalf("held device source = %q, want kos-storage", got)
	}
	if got := wireString(t, held, "reference"); got != "pool-a" {
		t.Fatalf("held device reference = %q, want pool-a", got)
	}

	unreferenced := wireObject(t, devices["sdb"], "occupancy")
	if got := wireString(t, unreferenced, "state"); got != "occupied" {
		t.Fatalf("device held without an object state = %q, want occupied", got)
	}
	if got := wireString(t, unreferenced, "source"); got != "kos-network" {
		t.Fatalf("device held without an object source = %q, want kos-network", got)
	}
	if reference, found := unreferenced["reference"]; found && reference != "" {
		t.Fatalf("a reference the collection did not report is invented: %v", reference)
	}

	free := wireObject(t, devices["sdc"], "occupancy")
	if got := wireString(t, free, "state"); got != "free" {
		t.Fatalf("free device state = %q, want free", got)
	}
	for _, key := range []string{"source", "reference"} {
		if value, found := free[key]; found && value != "" {
			t.Fatalf("a free device carries %q = %v", key, value)
		}
	}
}

// TestDeviceList__ShowsInvalidFactsAsInvalid checks that a fact object the
// validator marked invalid is shown as invalid and not as the facts of a normal
// device, while the valid node keeps its devices (DEVICE-AC-6, DEVICE-TC-9).
func TestDeviceList__ShowsInvalidFactsAsInvalid(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster := newTestCluster()
	cluster.node(t, "node-bad")
	cluster.node(t, "node-good")
	cluster.collected(t, "node-bad", &collected, testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk"})
	cluster.markInvalid(t, "node-bad")
	cluster.collected(t, "node-good", &collected, testDevice{Name: "sdb", Serial: "S-2", Kind: "disk"})

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemDeviceList)
	list := deviceListOf(t, value)
	bad, found := nodeDevicesNamed(list.Nodes, "node-bad")
	if !found {
		t.Fatalf("nodes = %+v, want node-bad", list.Nodes)
	}
	if !bad.Invalid || bad.EmptyReason != InvalidFactReason {
		t.Fatalf("invalid node = %+v, want invalid with %q", bad, InvalidFactReason)
	}
	if len(bad.Devices) != 0 {
		t.Fatalf("the invalid fact object is presented as a normal device: %+v", bad.Devices)
	}
	good, found := nodeDevicesNamed(list.Nodes, "node-good")
	if !found {
		t.Fatalf("nodes = %+v, want node-good", list.Nodes)
	}
	if good.Invalid {
		t.Fatalf("a valid fact object is marked invalid: %+v", good)
	}
	if len(good.Devices) != 1 {
		t.Fatalf("the valid node devices = %+v, want its one device", good.Devices)
	}
	for _, layer := range deviceLayers {
		if !layerOf(good.Devices[0], layer) {
			t.Fatalf("the valid device layer %q is not readable beside the invalid one", layer)
		}
	}
}

// TestDeviceList__UsesEachRecordsOwnObservation checks that a record's own
// collection time wins over the fact's, and a record without one falls back to
// the fact that covered it (DEVICE-AC-3, NODE-C-70).
func TestDeviceList__UsesEachRecordsOwnObservation(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	own := collected.Add(-5 * time.Minute)
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.collected(t, "node-a", &collected,
		testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk", ObservedAt: &own},
		testDevice{Name: "sdb", Serial: "S-2", Kind: "disk"},
	)

	value, observedAt := cluster.read(t, collected.Add(30*time.Second), ItemDeviceList)
	if !observedAt.Equal(collected) {
		t.Fatalf("device list observed at %v, want the fact time %v", observedAt, collected)
	}
	nodes := wireEntries(t, wire(t, value), "nodes")
	devices := byName(t, wireEntries(t, nodes[0], "devices"))
	if got := wireString(t, devices["nvme0"], "collectedAt"); got != own.UTC().Format(time.RFC3339) {
		t.Fatalf("nvme0 collectedAt = %q, want its own %q", got, own.UTC().Format(time.RFC3339))
	}
	if got := wireString(t, devices["sdb"], "collectedAt"); got != collected.UTC().Format(time.RFC3339) {
		t.Fatalf("sdb collectedAt = %q, want the fact time %q", got, collected.UTC().Format(time.RFC3339))
	}
}

func assertEmptyNode(t *testing.T, list deviceList, name, reason string) {
	t.Helper()
	node, found := nodeDevicesNamed(list.Nodes, name)
	if !found {
		t.Fatalf("nodes = %+v, want %s", list.Nodes, name)
	}
	if len(node.Devices) != 0 {
		t.Fatalf("node %s lists devices: %+v", name, node.Devices)
	}
	if node.EmptyReason != reason {
		t.Fatalf("node %s empty reason = %q, want %q", name, node.EmptyReason, reason)
	}
}

func layerOff(name string, layers *testLayers) {
	switch name {
	case "present":
		layers.Present = false
	case "recognized":
		layers.Recognized = false
	case "driverReady":
		layers.DriverReady = false
	case "published":
		layers.Published = false
	}
}

func layerOf(entry deviceEntry, name string) bool {
	switch name {
	case "present":
		return entry.Present
	case "recognized":
		return entry.Recognized
	case "driverReady":
		return entry.DriverReady
	default:
		return entry.Published
	}
}

func sortedKeys(index map[string]map[string]any) []string {
	keys := make([]string, 0, len(index))
	for key := range index {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedWireKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func equalStrings(left, right []string) bool {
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
