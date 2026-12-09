// Package projection verifies the projection staleness marker the shell sets
// from the observation time the product reports: items beyond the shell's bound
// are marked stale, a fresh projection carrying a stale record is not, and the
// projection, fact and invalid markers stay distinct. The marker is computed by
// the assembled shell over the product's readings, so this case runs here
// instead of the unit rate (DEVICE-AC-6, DEVICE-TC-9, DEVICE-TC-12, KOSD-C-13).
package projection

import (
	"context"
	"testing"
	"time"

	"github.com/tsic404/kosd/pkg/pages"
	"github.com/tsic404/kosd/pkg/write"

	"github.com/tsic404/kos-devicemanager/pkg/devicemanager"
	"github.com/tsic404/kos-devicemanager/tests/integration/fixtures"
)

func TestPageProjection__MarksItemsBeyondTheFreshnessBoundStale(t *testing.T) {
	readAt := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	fresh := readAt.Add(-30 * time.Second)
	beyond := readAt.Add(-25 * time.Hour)

	onTime := fixtures.Start()
	onTime.Node(t, "node-a")
	onTime.Collected(t, "node-a", &fresh, fixtures.Device{Name: "nvme0", Serial: "S-1", Kind: "disk"})
	page := readPage(t, onTime, readAt)
	if len(page.Items) != 4 {
		t.Fatalf("the device page carries %d items, want four", len(page.Items))
	}
	for _, item := range page.Items {
		if item.Stale {
			t.Fatalf("item %q is marked stale inside the freshness bound: %+v", item.ID, item)
		}
	}
	if stale := fixtures.Entries(t, fixtures.Wire(t, itemOf(t, page, devicemanager.ItemFactStaleness).Value), "devices"); len(stale) != 0 {
		t.Fatalf("the projection marker is reported as fact staleness: %+v", stale)
	}

	late := fixtures.Start()
	late.Node(t, "node-a")
	late.Collected(t, "node-a", &beyond, fixtures.Device{Name: "nvme0", Serial: "S-1", Kind: "disk"})
	page = readPage(t, late, readAt)
	for _, item := range page.Items {
		if !item.Stale {
			t.Fatalf("item %q is not marked stale beyond the freshness bound: %+v", item.ID, item)
		}
	}
}

func TestPageProjection__KeepsProjectionFactAndInvalidMarkersApart(t *testing.T) {
	readAt := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	beyond := readAt.Add(-25 * time.Hour)
	fresh := readAt.Add(-30 * time.Second)

	cluster := fixtures.Start()
	cluster.Node(t, "node-old")
	cluster.Node(t, "node-fresh")
	cluster.Node(t, "node-bad")
	cluster.Collected(t, "node-old", &beyond, fixtures.Device{Name: "nvme1", Serial: "S-1", Kind: "disk"})
	cluster.Collected(t, "node-fresh", &fresh, fixtures.Device{Name: "sdb", Serial: "S-2", Kind: "disk"})
	cluster.Collected(t, "node-bad", &fresh, fixtures.Device{Name: "nvme0", Serial: "S-3", Kind: "disk"})
	cluster.MarkInvalid(t, "node-bad")

	page := readPage(t, cluster, readAt)
	list := itemOf(t, page, devicemanager.ItemDeviceList)
	if !list.Stale {
		t.Fatal("the projection beyond the freshness bound carries no data stale marker")
	}
	stale := fixtures.Entries(t, fixtures.Wire(t, itemOf(t, page, devicemanager.ItemFactStaleness).Value), "devices")
	if len(stale) != 1 || fixtures.String(t, stale[0], "node") != "node-old" {
		t.Fatalf("fact staleness = %+v, want only node-old", stale)
	}
	nodes := fixtures.ByName(t, fixtures.Entries(t, fixtures.Wire(t, list.Value), "nodes"))
	if !marked(t, nodes["node-bad"]) {
		t.Fatalf("the invalid node is not marked invalid beside both staleness markers: %+v", nodes["node-bad"])
	}
	if marked(t, nodes["node-old"]) {
		t.Fatalf("a stale node is marked invalid instead of stale: %+v", nodes["node-old"])
	}
	if marked(t, nodes["node-fresh"]) {
		t.Fatalf("a fresh node is marked invalid: %+v", nodes["node-fresh"])
	}
}

func TestPageProjection__StaysFreshForAFreshFactCarryingAStaleRecord(t *testing.T) {
	readAt := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	fresh := readAt.Add(-30 * time.Second)
	staleEntry := readAt.Add(-25 * time.Hour)

	cluster := fixtures.Start()
	cluster.Node(t, "node-a")
	cluster.Collected(t, "node-a", &fresh,
		fixtures.Device{Name: "nvme0", Serial: "S-1", Kind: "disk", ObservedAt: &staleEntry})

	page := readPage(t, cluster, readAt)
	list := itemOf(t, page, devicemanager.ItemDeviceList)
	if list.Stale {
		t.Fatal("a fresh projection is marked stale because one record is stale")
	}
	stale := fixtures.Entries(t, fixtures.Wire(t, itemOf(t, page, devicemanager.ItemFactStaleness).Value), "devices")
	if len(stale) != 1 || fixtures.String(t, stale[0], "device") != "nvme0" {
		t.Fatalf("fact staleness = %+v, want nvme0 and its own observation", stale)
	}
}

func readPage(t *testing.T, cluster *fixtures.Cluster, readAt time.Time) pages.Page {
	t.Helper()
	now := func() time.Time { return readAt }
	assessment := fixtures.Install(t, fixtures.Component{Name: "kos-devicemanager", Declaration: devicemanager.Declaration()})
	shell := fixtures.Shell(assessment, &devicemanager.Readings{Dynamic: cluster.Dynamic, Now: now}, now)
	page, failure := shell.Read(context.Background(), fixtures.Session(write.RoleGuest), devicemanager.PageDevices)
	if failure != nil {
		t.Fatalf("read the device page: %+v", failure)
	}
	return page
}

func itemOf(t *testing.T, page pages.Page, id string) pages.Item {
	t.Helper()
	item, found := fixtures.ItemOf(page, id)
	if !found {
		t.Fatalf("page carries no %q item: %+v", id, page.Items)
	}
	return item
}

// marked reports the invalid marker of one node entry; a node without the
// marker carries no field, which is an unmarked node rather than an error.
func marked(t *testing.T, entry map[string]any) bool {
	t.Helper()
	raw, found := entry["invalid"]
	if !found {
		return false
	}
	flag, ok := raw.(bool)
	if !ok {
		t.Fatalf("invalid marker = %T, want a boolean", raw)
	}
	return flag
}
