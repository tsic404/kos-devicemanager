// Package readonly verifies the rendered read-only boundary of the device page
// in each state. Every state is built and read on its own — complete, empty,
// alerting and mixed — its expected content is asserted first, and only then is
// the rendered page audited for write entries at any depth. The shell renders
// the page from the declaration and readings, so this case runs here and does
// not count toward the unit rate (DEVICE-AC-7, DEVICE-TC-10, DEVICE-C-7).
package readonly

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tsic404/kosd/pkg/pages"
	"github.com/tsic404/kosd/pkg/write"

	"github.com/tsic404/kos-devicemanager/pkg/devicemanager"
	"github.com/tsic404/kos-devicemanager/tests/integration/fixtures"
)

func TestRenderedDevicePage__CarriesNoWriteEntryInAnyState(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	now := collected.Add(30 * time.Second)
	alerting := fixtures.Layers{Present: true, Recognized: true, DriverReady: false, Published: true}

	states := []struct {
		name   string
		build  func(*testing.T) *fixtures.Cluster
		verify func(*testing.T, pages.Page)
	}{
		{"complete", func(t *testing.T) *fixtures.Cluster {
			cluster := fixtures.Start()
			cluster.Node(t, "node-a")
			cluster.Collected(t, "node-a", &collected,
				fixtures.Device{Name: "nvme0", Serial: "S-1", Kind: "disk",
					Occupancy: &fixtures.Occupancy{Source: "kos-storage", Reference: "pool-a"}},
				fixtures.Device{Name: "sda", Serial: "S-2", Kind: "disk"})
			return cluster
		}, func(t *testing.T, page pages.Page) {
			nodes := deviceNodes(t, page)
			if len(nodes) != 1 || len(fixtures.Entries(t, nodes["node-a"], "devices")) != 2 {
				t.Fatalf("complete device list = %+v, want node-a with two devices", nodes)
			}
			devices := fixtures.ByName(t, fixtures.Entries(t, nodes["node-a"], "devices"))
			nvme, found := devices["nvme0"]
			if !found {
				t.Fatalf("complete devices = %+v, want nvme0", devices)
			}
			occupancy := objectOf(t, nvme, "occupancy")
			if got := fixtures.String(t, occupancy, "state"); got != "occupied" {
				t.Fatalf("complete nvme0 state = %q, want occupied", got)
			}
			for _, name := range []string{"nvme0", "sda"} {
				entry := devices[name]
				for _, layer := range []string{"present", "recognized", "driverReady", "published"} {
					if !fixtures.Bool(t, entry, layer) {
						t.Fatalf("complete %s layer %q = false, want every layer on", name, layer)
					}
				}
			}
			if reason, found := nodes["node-a"]["emptyReason"]; found && reason != "" {
				t.Fatalf("complete node-a carries emptyReason %v", reason)
			}
			if alerts := alertsOnPage(t, page); len(alerts) != 0 {
				t.Fatalf("a complete page raises alerts: %+v", alerts)
			}
		}},
		{"empty", func(t *testing.T) *fixtures.Cluster {
			cluster := fixtures.Start()
			cluster.Node(t, "node-a")
			cluster.Node(t, "node-b")
			cluster.Collected(t, "node-a", &collected)
			return cluster
		}, func(t *testing.T, page pages.Page) {
			nodes := deviceNodes(t, page)
			if len(nodes) != 2 {
				t.Fatalf("empty device list = %+v, want both nodes", nodes)
			}
			if got := fixtures.String(t, nodes["node-a"], "emptyReason"); got != devicemanager.NoDevicesReason {
				t.Fatalf("node-a empty reason = %q, want %q", got, devicemanager.NoDevicesReason)
			}
			if got := fixtures.String(t, nodes["node-b"], "emptyReason"); got != devicemanager.NoDeviceFactsReason {
				t.Fatalf("node-b empty reason = %q, want %q", got, devicemanager.NoDeviceFactsReason)
			}
			for _, name := range []string{"node-a", "node-b"} {
				if devices := fixtures.Entries(t, nodes[name], "devices"); len(devices) != 0 {
					t.Fatalf("empty node %s lists devices: %+v", name, devices)
				}
			}
			if alerts := alertsOnPage(t, page); len(alerts) != 0 {
				t.Fatalf("an empty page raises alerts: %+v", alerts)
			}
		}},
		{"alerting", func(t *testing.T) *fixtures.Cluster {
			cluster := fixtures.Start()
			cluster.Node(t, "node-a")
			cluster.Collected(t, "node-a", &collected,
				fixtures.Device{Name: "nvme0", Serial: "S-1", Kind: "disk", Layers: &alerting})
			return cluster
		}, func(t *testing.T, page pages.Page) {
			alerts := alertsOnPage(t, page)
			if len(alerts) != 1 {
				t.Fatalf("alerting page alerts = %+v, want one", alerts)
			}
			alert := alerts[0]
			if got := fixtures.String(t, alert, "node") + "/" + fixtures.String(t, alert, "device") + "/" + fixtures.String(t, alert, "layer"); got != "node-a/nvme0/driverReady" {
				t.Fatalf("alert = %q, want node-a/nvme0/driverReady", got)
			}
			devices := fixtures.ByName(t, fixtures.Entries(t, deviceNodes(t, page)["node-a"], "devices"))
			if fixtures.Bool(t, devices["nvme0"], "driverReady") {
				t.Fatalf("alerting nvme0 = %+v, want driverReady false", devices["nvme0"])
			}
			if len(devices) != 1 {
				t.Fatalf("alerting devices = %+v, want only nvme0", devices)
			}
			device := devices["nvme0"]
			if !fixtures.Bool(t, device, "present") || !fixtures.Bool(t, device, "recognized") || fixtures.Bool(t, device, "driverReady") || !fixtures.Bool(t, device, "published") {
				t.Fatalf("alerting nvme0 layers = %+v, want only driverReady off", device)
			}
		}},
		{"mixed", func(t *testing.T) *fixtures.Cluster {
			cluster := fixtures.Start()
			cluster.Node(t, "node-a")
			cluster.Node(t, "node-b")
			cluster.Node(t, "node-c")
			cluster.Collected(t, "node-a", &collected, fixtures.Device{Name: "sda", Serial: "S-1", Kind: "disk"})
			cluster.Collected(t, "node-b", &collected)
			cluster.Collected(t, "node-c", &collected,
				fixtures.Device{Name: "nvme0", Serial: "S-2", Kind: "disk", Layers: &alerting})
			return cluster
		}, func(t *testing.T, page pages.Page) {
			nodes := deviceNodes(t, page)
			if len(nodes) != 3 {
				t.Fatalf("mixed device list = %+v, want three nodes", nodes)
			}
			if devices := fixtures.Entries(t, nodes["node-a"], "devices"); len(devices) != 1 {
				t.Fatalf("mixed healthy node = %+v, want one device", devices)
			}
			healthy := fixtures.ByName(t, fixtures.Entries(t, nodes["node-a"], "devices"))
			sda, found := healthy["sda"]
			if !found {
				t.Fatalf("mixed healthy node = %+v, want sda", healthy)
			}
			for _, layer := range []string{"present", "recognized", "driverReady", "published"} {
				if !fixtures.Bool(t, sda, layer) {
					t.Fatalf("mixed sda layer %q = false, want every layer on", layer)
				}
			}
			if got := fixtures.String(t, nodes["node-b"], "emptyReason"); got != devicemanager.NoDevicesReason {
				t.Fatalf("mixed empty node reason = %q, want %q", got, devicemanager.NoDevicesReason)
			}
			if devices := fixtures.Entries(t, nodes["node-b"], "devices"); len(devices) != 0 {
				t.Fatalf("mixed empty node lists devices: %+v", devices)
			}
			devices := fixtures.ByName(t, fixtures.Entries(t, nodes["node-c"], "devices"))
			if fixtures.Bool(t, devices["nvme0"], "driverReady") {
				t.Fatalf("mixed alerting device = %+v, want driverReady false", devices["nvme0"])
			}
			nvme := devices["nvme0"]
			if !fixtures.Bool(t, nvme, "present") || !fixtures.Bool(t, nvme, "recognized") || fixtures.Bool(t, nvme, "driverReady") || !fixtures.Bool(t, nvme, "published") {
				t.Fatalf("mixed nvme0 layers = %+v, want only driverReady off", nvme)
			}
			alerts := alertsOnPage(t, page)
			if len(alerts) != 1 {
				t.Fatalf("mixed page alerts = %+v, want one", alerts)
			}
			alert := alerts[0]
			if got := fixtures.String(t, alert, "node") + "/" + fixtures.String(t, alert, "device") + "/" + fixtures.String(t, alert, "layer"); got != "node-c/nvme0/driverReady" {
				t.Fatalf("mixed alert = %q, want node-c/nvme0/driverReady", got)
			}
		}},
	}

	for _, state := range states {
		t.Run(state.name, func(t *testing.T) {
			page := renderPage(t, state.build(t), now)
			if len(page.Items) == 0 {
				t.Fatal("the rendered page carries no item, so the audit would pass vacuously")
			}
			state.verify(t, page)
			assertNoWriteSurface(t, page)
		})
	}
}

// deviceNodes returns the device list entries of one rendered page, indexed by
// node name.
func deviceNodes(t *testing.T, page pages.Page) map[string]map[string]any {
	t.Helper()
	item := itemOf(t, page, devicemanager.ItemDeviceList)
	return fixtures.ByName(t, fixtures.Entries(t, fixtures.Wire(t, item.Value), "nodes"))
}

// alertsOnPage returns the alert entries of one rendered page.
func alertsOnPage(t *testing.T, page pages.Page) []map[string]any {
	t.Helper()
	item := itemOf(t, page, devicemanager.ItemLayerAlerts)
	return fixtures.Entries(t, fixtures.Wire(t, item.Value), "alerts")
}

func itemOf(t *testing.T, page pages.Page, id string) pages.Item {
	t.Helper()
	item, found := fixtures.ItemOf(page, id)
	if !found {
		t.Fatalf("page carries no %q item: %+v", id, page.Items)
	}
	return item
}

func objectOf(t *testing.T, object map[string]any, key string) map[string]any {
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

func renderPage(t *testing.T, cluster *fixtures.Cluster, now time.Time) pages.Page {
	t.Helper()
	clock := func() time.Time { return now }
	assessment := fixtures.Install(t, fixtures.Component{Name: "kos-devicemanager", Declaration: devicemanager.Declaration()})
	shell := fixtures.Shell(assessment, &devicemanager.Readings{Dynamic: cluster.Dynamic, Now: clock}, clock)
	page, failure := shell.Read(context.Background(), fixtures.Session(write.RoleGuest), devicemanager.PageDevices)
	if failure != nil {
		t.Fatalf("read the device page: %+v", failure)
	}
	return page
}

// assertNoWriteSurface checks one rendered page as the browser receives it.
func assertNoWriteSurface(t *testing.T, page pages.Page) {
	t.Helper()
	if !page.ReadOnly || page.ReadOnlyReason != devicemanager.ReadOnlyReason {
		t.Fatalf("page readOnly=%v reason=%q, want %q", page.ReadOnly, page.ReadOnlyReason, devicemanager.ReadOnlyReason)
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
