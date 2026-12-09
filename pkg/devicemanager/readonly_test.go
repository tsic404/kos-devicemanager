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
// and audits what the product owns: the declaration is read-only with its
// reason, offers no action, no item declares an action, and neither the
// declaration nor the resolved values carry an action or modification entry at
// any depth (DEVICE-AC-7, DEVICE-TC-10, DEVICE-C-7).
func TestDevicePage__CarriesNoWriteSurfaceInItsDeclarationAndValues(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	now := collected.Add(30 * time.Second)
	alerting := testLayers{Present: true, Recognized: true, DriverReady: false, Published: true}

	states := []struct {
		name  string
		build func(*testing.T) *testCluster
	}{
		{"complete", func(t *testing.T) *testCluster {
			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.collected(t, "node-a", &collected,
				testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk",
					Occupancy: &testOccupancy{Source: "kos-storage", Reference: "pool-a"}},
				testDevice{Name: "sda", Serial: "S-2", Kind: "disk"})
			return cluster
		}},
		{"empty", func(t *testing.T) *testCluster {
			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.node(t, "node-b")
			cluster.collected(t, "node-a", &collected)
			return cluster
		}},
		{"alerting", func(t *testing.T) *testCluster {
			cluster := newTestCluster()
			cluster.node(t, "node-a")
			cluster.collected(t, "node-a", &collected,
				testDevice{Name: "nvme0", Serial: "S-1", Kind: "disk", Layers: &alerting})
			return cluster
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
