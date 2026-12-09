package devicemanager

import (
	"testing"
	"time"
)

// TestLayerAlerts__RaisesOneAlertPerMissingLayer turns one layer off at a time:
// exactly that device and that layer raise an alert, the other three layers and
// the other device raise none, and the alert names no inferred cause
// (DEVICE-AC-5, DEVICE-TC-7).
func TestLayerAlerts__RaisesOneAlertPerMissingLayer(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	for _, missing := range deviceLayers {
		t.Run(missing, func(t *testing.T) {
			layers := testLayers{Present: true, Recognized: true, DriverReady: true, Published: true}
			layerOff(missing, &layers)

			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.collected(t, "node-a", &collected,
				testDevice{Name: "nvme0", Serial: "S-1", Model: "PM9A3", Kind: "disk", Layers: &layers},
				testDevice{Name: "sdb", Serial: "S-2", Model: "PM9A3", Kind: "disk"})

			value, observedAt := cluster.read(t, collected.Add(30*time.Second), ItemLayerAlerts)
			if !observedAt.Equal(collected) {
				t.Fatalf("alert item observed at %v, want the fact time %v", observedAt, collected)
			}
			alerts := alertsOf(t, value)
			if len(alerts) != 1 {
				t.Fatalf("alerts = %+v, want only the %q alert of nvme0", alerts, missing)
			}
			if want := (layerAlert{Node: "node-a", Device: "nvme0", Layer: missing}); alerts[0] != want {
				t.Fatalf("alert = %+v, want %+v", alerts[0], want)
			}
			decoded := wire(t, value)
			entries := wireEntries(t, decoded, "alerts")
			if len(entries) != 1 {
				t.Fatalf("wire alerts = %+v, want one alert", entries)
			}
			if fields := sortedWireKeys(entries[0]); !equalStrings(fields, []string{"device", "layer", "node"}) {
				t.Fatalf("alert fields = %v, want the device and the layer only, without an inferred cause", fields)
			}
		})
	}
}

// TestLayerAlerts__KeepsOtherNodesReadableAfterAFailedCollection checks that a
// node with no collection raises no alert, keeps its empty state, and does not
// take the alerting node or its layers off the page (DEVICE-AC-5, DEVICE-TC-7).
func TestLayerAlerts__KeepsOtherNodesReadableAfterAFailedCollection(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	missing := testLayers{Present: true, Recognized: false, DriverReady: true, Published: false}
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.node(t, "node-b")
	cluster.collected(t, "node-a", &collected,
		testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk", Layers: &missing},
		testDevice{Name: "sdb", Serial: "S-2", Kind: "disk"})

	value, _ := cluster.read(t, collected.Add(30*time.Second), ItemLayerAlerts)
	alerts := alertsOf(t, value)
	want := []layerAlert{
		{Node: "node-a", Device: "nvme0", Layer: "recognized"},
		{Node: "node-a", Device: "nvme0", Layer: "published"},
	}
	if len(alerts) != len(want) {
		t.Fatalf("alerts = %+v, want one alert per missing layer of nvme0", alerts)
	}
	for index := range want {
		if alerts[index] != want[index] {
			t.Fatalf("alert %d = %+v, want %+v", index, alerts[index], want[index])
		}
	}

	listValue, _ := cluster.read(t, collected.Add(30*time.Second), ItemDeviceList)
	list := deviceListOf(t, listValue)
	if len(list.Nodes) != 2 {
		t.Fatalf("device list nodes = %+v, want both nodes", list.Nodes)
	}
	silent, found := nodeDevicesNamed(list.Nodes, "node-b")
	if !found {
		t.Fatalf("device list nodes = %+v, want node-b", list.Nodes)
	}
	if len(silent.Devices) != 0 || silent.EmptyReason == "" {
		t.Fatalf("the node without collection = %+v, want no devices and a reason", silent)
	}
	alerting, found := nodeDevicesNamed(list.Nodes, "node-a")
	if !found {
		t.Fatalf("device list nodes = %+v, want node-a", list.Nodes)
	}
	devices := make(map[string]deviceEntry, len(alerting.Devices))
	for _, entry := range alerting.Devices {
		devices[entry.Name] = entry
	}
	for _, name := range []string{"nvme0", "sdb"} {
		if _, found := devices[name]; !found {
			t.Fatalf("node-a devices = %+v, want %s beside the alerts", alerting.Devices, name)
		}
	}
	nvme := devices["nvme0"]
	for _, layer := range deviceLayers {
		if got, want := layerOf(nvme, layer), layer != "recognized" && layer != "published"; got != want {
			t.Fatalf("nvme0 layer %q = %v beside the alert, want %v", layer, got, want)
		}
	}
}

// TestFactStaleness__MarksOnlyRecordsBeyondTheBound reads three nodes at one
// moment: a record beyond the bound, a record inside it and a record exactly at
// it. Only the first is marked, with the moment its own record was observed,
// and the stale device stays on the device list (DEVICE-AC-6, DEVICE-TC-8).
func TestFactStaleness__MarksOnlyRecordsBeyondTheBound(t *testing.T) {
	readAt := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	factBeyond := readAt.Add(-25 * time.Hour)
	entryBeyond := readAt.Add(-26 * time.Hour)
	inside := readAt.Add(-time.Hour)
	entryInside := readAt.Add(-30 * time.Minute)
	atBound := readAt.Add(-24 * time.Hour)

	cluster := newTestCluster()
	cluster.node(t, "node-old")
	cluster.node(t, "node-inside")
	cluster.node(t, "node-edge")
	cluster.collected(t, "node-old", &factBeyond,
		testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk", ObservedAt: &entryBeyond})
	cluster.collected(t, "node-inside", &inside,
		testDevice{Name: "sdb", Serial: "S-2", Kind: "disk", ObservedAt: &entryInside})
	cluster.collected(t, "node-edge", &atBound, testDevice{Name: "sdc", Serial: "S-3", Kind: "disk"})

	value, observedAt := cluster.read(t, readAt, ItemFactStaleness)
	if !observedAt.Equal(factBeyond) {
		t.Fatalf("staleness item observed at %v, want the oldest fact time %v", observedAt, factBeyond)
	}
	stale := staleOf(t, value)
	if len(stale) != 1 {
		t.Fatalf("stale devices = %+v, want only the device beyond the bound", stale)
	}
	want := staleDevice{
		Node:           "node-old",
		Device:         "nvme0",
		LastObservedAt: entryBeyond.UTC().Format(time.RFC3339),
	}
	if stale[0] != want {
		t.Fatalf("stale device = %+v, want %+v", stale[0], want)
	}

	listValue, _ := cluster.read(t, readAt, ItemDeviceList)
	list := deviceListOf(t, listValue)
	old, found := nodeDevicesNamed(list.Nodes, "node-old")
	if !found {
		t.Fatalf("device list nodes = %+v, want node-old", list.Nodes)
	}
	if len(old.Devices) != 1 || old.Devices[0].Name != "nvme0" {
		t.Fatalf("a stale device left the device list: %+v", old.Devices)
	}
}

// TestFactStaleness__ReportsEachRecordsOwnObservation checks that a record
// whose own observation is older than its fact is marked with the record's
// time, and the item's projection observation stays the fact's (DEVICE-AC-6,
// DEVICE-TC-12).
func TestFactStaleness__ReportsEachRecordsOwnObservation(t *testing.T) {
	readAt := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	factTime := readAt.Add(-30 * time.Second)
	recordTime := readAt.Add(-25 * time.Hour)
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.collected(t, "node-a", &factTime,
		testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk", ObservedAt: &recordTime})

	value, observedAt := cluster.read(t, readAt, ItemFactStaleness)
	if !observedAt.Equal(factTime) {
		t.Fatalf("staleness item observed at %v, want the fact time %v", observedAt, factTime)
	}
	stale := staleOf(t, value)
	if len(stale) != 1 || stale[0].LastObservedAt != recordTime.UTC().Format(time.RFC3339) {
		t.Fatalf("stale devices = %+v, want nvme0 at its own record time %v", stale, recordTime)
	}

	listValue, _ := cluster.read(t, readAt, ItemDeviceList)
	nodes := deviceListOf(t, listValue).Nodes
	devices := map[string]deviceEntry{}
	for _, entry := range nodes[0].Devices {
		devices[entry.Name] = entry
	}
	if got := devices["nvme0"].CollectedAt; got != recordTime.UTC().Format(time.RFC3339) {
		t.Fatalf("device list collection time = %q, want the record's own %q", got, recordTime.UTC().Format(time.RFC3339))
	}
}

// TestFactStaleness__DoesNotMarkARecordWithoutAnObservation checks that a
// record whose collection states no time cannot be judged and is not marked,
// and the item falls back to the read clock (DEVICE-AC-6, NODE-C-70).
func TestFactStaleness__DoesNotMarkARecordWithoutAnObservation(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	cluster := newTestCluster()
	cluster.node(t, "node-a")
	cluster.collected(t, "node-a", nil, testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk"})

	value, observedAt := cluster.read(t, now, ItemFactStaleness)
	if !observedAt.Equal(now) {
		t.Fatalf("staleness item observed at %v, want the read clock %v", observedAt, now)
	}
	if stale := staleOf(t, value); len(stale) != 0 {
		t.Fatalf("a record without an observation is marked stale: %+v", stale)
	}
}

// TestFactStaleness__KeepsInvalidAndStaleApart checks that an invalid fact is
// not reported as fact staleness and a stale fact is not marked invalid. The
// invalid fact is beyond the bound too, so only the invalid marker keeps it out
// (DEVICE-AC-6, DEVICE-TC-9).
func TestFactStaleness__KeepsInvalidAndStaleApart(t *testing.T) {
	readAt := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	beyond := readAt.Add(-25 * time.Hour)
	cluster := newTestCluster()
	cluster.node(t, "node-old")
	cluster.node(t, "node-bad")
	cluster.collected(t, "node-old", &beyond, testDevice{Name: "nvme1", Serial: "S-1", Kind: "disk"})
	cluster.collected(t, "node-bad", &beyond, testDevice{Name: "nvme0", Serial: "S-2", Kind: "disk"})
	cluster.markInvalid(t, "node-bad")

	staleValue, _ := cluster.read(t, readAt, ItemFactStaleness)
	stale := staleOf(t, staleValue)
	if len(stale) != 1 || stale[0].Node != "node-old" {
		t.Fatalf("stale devices = %+v, want only node-old", stale)
	}
	for _, entry := range stale {
		if entry.Node == "node-bad" {
			t.Fatalf("an invalid fact is reported as fact staleness: %+v", entry)
		}
	}

	listValue, _ := cluster.read(t, readAt, ItemDeviceList)
	list := deviceListOf(t, listValue)
	bad, found := nodeDevicesNamed(list.Nodes, "node-bad")
	if !found || !bad.Invalid {
		t.Fatalf("invalid node = %+v, want it marked invalid", bad)
	}
	old, found := nodeDevicesNamed(list.Nodes, "node-old")
	if !found || old.Invalid {
		t.Fatalf("stale node = %+v, want it not marked invalid", old)
	}
}
