package devicemanager

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestDevicePage__CarriesNoWriteSurfaceInItsDeclarationAndValues builds the
// page values for each state on its own — complete, empty, alerting and mixed —
// checks the values reached the preset state, then audits what the product owns:
// the declaration is read-only with its reason, offers no action, no item
// declares an action, and neither the declaration nor the resolved values carry
// an action or modification entry at any depth (DEVICE-AC-7, DEVICE-TC-10,
// DEVICE-C-7).
func TestDevicePage__CarriesNoWriteSurfaceInItsDeclarationAndValues(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	now := collected.Add(30 * time.Second)
	alerting := testLayers{Present: true, Recognized: true, DriverReady: false, Published: true}

	states := []struct {
		name   string
		build  func(*testing.T) *testCluster
		verify func(*testing.T, map[string]any)
	}{
		{"complete", func(t *testing.T) *testCluster {
			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.collected(t, "node-a", &collected,
				testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk",
					Occupancy: &testOccupancy{Source: "kos-storage", Reference: "pool-a"}},
				testDevice{Name: "sda", Serial: "S-2", Kind: "disk"})
			return cluster
		}, func(t *testing.T, values map[string]any) {
			list := deviceListOf(t, values[ItemDeviceList])
			if len(list.Nodes) != 1 || list.Nodes[0].Name != "node-a" || len(list.Nodes[0].Devices) != 2 {
				t.Fatalf("complete device list = %+v, want node-a with two devices", list.Nodes)
			}
			nvme, found := deviceNamed(list.Nodes[0].Devices, "nvme0")
			if !found {
				t.Fatalf("complete devices = %+v, want nvme0", list.Nodes[0].Devices)
			}
			if nvme.Occupancy.State != occupancyOccupied || nvme.Occupancy.Source != "kos-storage" || nvme.Occupancy.Reference != "pool-a" {
				t.Fatalf("complete nvme0 occupancy = %+v, want the occupied device", nvme.Occupancy)
			}
			for _, name := range []string{"nvme0", "sda"} {
				entry, found := deviceNamed(list.Nodes[0].Devices, name)
				if !found {
					t.Fatalf("complete devices = %+v, want %s", list.Nodes[0].Devices, name)
				}
				for _, layer := range deviceLayers {
					if !layerOf(entry, layer) {
						t.Fatalf("complete %s layer %q = false, want every layer on", name, layer)
					}
				}
			}
			if list.Nodes[0].EmptyReason != "" {
				t.Fatalf("complete node carries emptyReason %q", list.Nodes[0].EmptyReason)
			}
			if alerts := alertsOf(t, values[ItemLayerAlerts]); len(alerts) != 0 {
				t.Fatalf("a complete page raises alerts: %+v", alerts)
			}
		}},
		{"empty", func(t *testing.T) *testCluster {
			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.node(t, "node-b")
			cluster.collected(t, "node-a", &collected)
			return cluster
		}, func(t *testing.T, values map[string]any) {
			list := deviceListOf(t, values[ItemDeviceList])
			if len(list.Nodes) != 2 {
				t.Fatalf("empty device list = %+v, want both nodes", list.Nodes)
			}
			assertEmptyNode(t, list, "node-a", NoDevicesReason)
			assertEmptyNode(t, list, "node-b", NoDeviceFactsReason)
			if alerts := alertsOf(t, values[ItemLayerAlerts]); len(alerts) != 0 {
				t.Fatalf("an empty page raises alerts: %+v", alerts)
			}
		}},
		{"alerting", func(t *testing.T) *testCluster {
			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.collected(t, "node-a", &collected,
				testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk", Layers: &alerting})
			return cluster
		}, func(t *testing.T, values map[string]any) {
			alerts := alertsOf(t, values[ItemLayerAlerts])
			if len(alerts) != 1 || alerts[0] != (layerAlert{Node: "node-a", Device: "nvme0", Layer: "driverReady"}) {
				t.Fatalf("alerting page alerts = %+v, want the driverReady alert of nvme0", alerts)
			}
			list := deviceListOf(t, values[ItemDeviceList])
			node, found := nodeDevicesNamed(list.Nodes, "node-a")
			if !found || len(node.Devices) != 1 {
				t.Fatalf("alerting device list = %+v, want node-a with one device", list.Nodes)
			}
			device := node.Devices[0]
			if device.Name != "nvme0" || !device.Present || !device.Recognized || device.DriverReady || !device.Published {
				t.Fatalf("alerting nvme0 layers = %+v, want every layer but driverReady", device)
			}
		}},
		{"mixed", func(t *testing.T) *testCluster {
			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.node(t, "node-b")
			cluster.node(t, "node-c")
			cluster.collected(t, "node-a", &collected, testDevice{Name: "sda", Serial: "S-1", Kind: "disk"})
			cluster.collected(t, "node-b", &collected)
			cluster.collected(t, "node-c", &collected,
				testDevice{Name: "nvme0", Serial: "S-2", Kind: "disk", Layers: &alerting})
			return cluster
		}, func(t *testing.T, values map[string]any) {
			list := deviceListOf(t, values[ItemDeviceList])
			if len(list.Nodes) != 3 {
				t.Fatalf("mixed device list = %+v, want three nodes", list.Nodes)
			}
			healthy, found := nodeDevicesNamed(list.Nodes, "node-a")
			if !found || len(healthy.Devices) != 1 || healthy.Devices[0].Name != "sda" {
				t.Fatalf("mixed healthy node = %+v, want sda", healthy)
			}
			assertEmptyNode(t, list, "node-b", NoDevicesReason)
			alerted, found := nodeDevicesNamed(list.Nodes, "node-c")
			if !found || len(alerted.Devices) != 1 || alerted.Devices[0].DriverReady {
				t.Fatalf("mixed alerting node = %+v, want nvme0 with driverReady false", alerted)
			}
			alerts := alertsOf(t, values[ItemLayerAlerts])
			if len(alerts) != 1 || alerts[0] != (layerAlert{Node: "node-c", Device: "nvme0", Layer: "driverReady"}) {
				t.Fatalf("mixed page alerts = %+v, want the driverReady alert of node-c", alerts)
			}
		}},
	}

	for _, state := range states {
		t.Run(state.name, func(t *testing.T) {
			cluster := state.build(t)
			page := DevicesPage()
			if !page.ReadOnly || page.ReadOnlyReason != ReadOnlyReason {
				t.Fatalf("page readOnly=%v reason=%q, want %q", page.ReadOnly, page.ReadOnlyReason, ReadOnlyReason)
			}
			if len(page.Actions) != 0 {
				t.Fatalf("the read-only page declares actions: %+v", page.Actions)
			}
			values := make(map[string]any, len(page.Items))
			for _, item := range page.Items {
				if item.Action != "" || item.Reason != "" || item.Store != "" {
					t.Fatalf("read-only item %q declares a modification surface: %+v", item.ID, item)
				}
				value, _ := cluster.read(t, now, item.ID)
				values[item.ID] = value
			}
			state.verify(t, values)

			encoded, err := json.Marshal(map[string]any{"page": page, "values": values})
			if err != nil {
				t.Fatalf("encode the page declaration and values: %v", err)
			}
			var decoded any
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("decode the page declaration and values: %v", err)
			}
			walkForWriteSurface(t, decoded, "payload")
			for _, forbidden := range []string{"电源", "BIOS", "RAID", "风扇", "释放", "改派", "重新采集", "修复"} {
				if strings.Contains(string(encoded), forbidden) {
					t.Fatalf("the page declaration or values carry the forbidden entry %q", forbidden)
				}
			}
		})
	}
}

// deviceNamed returns one device entry by identity.
func deviceNamed(devices []deviceEntry, name string) (deviceEntry, bool) {
	for _, device := range devices {
		if device.Name == name {
			return device, true
		}
	}
	return deviceEntry{}, false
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
