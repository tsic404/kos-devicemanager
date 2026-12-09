// Package readonly verifies the rendered read-only boundary of the device page
// in each state. Every state is built and read on its own — complete, empty,
// alerting and mixed — and the rendered page is audited for write entries at any
// depth. The shell renders the page from the declaration and readings, so this
// case runs here and does not count toward the unit rate (DEVICE-AC-7,
// DEVICE-TC-10, DEVICE-C-7).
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
		name  string
		build func(*testing.T) *fixtures.Cluster
	}{
		{"complete", func(t *testing.T) *fixtures.Cluster {
			cluster := fixtures.Start()
			cluster.Node(t, "node-a")
			cluster.Collected(t, "node-a", &collected,
				fixtures.Device{Name: "nvme0", Serial: "S-1", Kind: "disk",
					Occupancy: &fixtures.Occupancy{Source: "kos-storage", Reference: "pool-a"}},
				fixtures.Device{Name: "sda", Serial: "S-2", Kind: "disk"})
			return cluster
		}},
		{"empty", func(t *testing.T) *fixtures.Cluster {
			cluster := fixtures.Start()
			cluster.Node(t, "node-a")
			cluster.Node(t, "node-b")
			cluster.Collected(t, "node-a", &collected)
			return cluster
		}},
		{"alerting", func(t *testing.T) *fixtures.Cluster {
			cluster := fixtures.Start()
			cluster.Node(t, "node-a")
			cluster.Collected(t, "node-a", &collected,
				fixtures.Device{Name: "nvme0", Serial: "S-1", Kind: "disk", Layers: &alerting})
			return cluster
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
		}},
	}

	for _, state := range states {
		t.Run(state.name, func(t *testing.T) {
			page := renderPage(t, state.build(t), now)
			assertNoWriteSurface(t, page)
		})
	}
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
