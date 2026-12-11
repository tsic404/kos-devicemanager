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
	collected := time.Date(2026, 3, 2, 11, 57, 0, 0, time.UTC)
	insideRead := collected.Add(30 * time.Second)
	beyondRead := collected.Add(3 * time.Minute)

	cluster := fixtures.Start()
	cluster.Node(t, "node-a")
	cluster.Collected(t, "node-a", &collected, fixtures.Device{Name: "nvme0", Serial: "S-1", Kind: "disk"})

	page := readPage(t, cluster, insideRead)
	assertDeviceListed(t, page, "node-a", "nvme0")
	assertDeclaredItems(t, page)
	for _, item := range page.Items {
		if item.Stale {
			t.Fatalf("item %q is marked stale inside the freshness bound: %+v", item.ID, item)
		}
	}
	if stale := fixtureStale(t, page); len(stale) != 0 {
		t.Fatalf("the projection marker is reported as fact staleness: %+v", stale)
	}

	// Only the two-minute projection bound is crossed here; the fact is three
	// minutes old and stays inside the twenty-four-hour fact bound, so the
	// projection is stale while the fact staleness list stays empty.
	page = readPage(t, cluster, beyondRead)
	assertDeviceListed(t, page, "node-a", "nvme0")
	assertDeclaredItems(t, page)
	for _, item := range page.Items {
		if !item.Stale {
			t.Fatalf("item %q is not marked stale beyond the projection bound: %+v", item.ID, item)
		}
	}
	if stale := fixtureStale(t, page); len(stale) != 0 {
		t.Fatalf("a fact inside the fact bound is reported as fact staleness: %+v", stale)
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
	for _, name := range []string{"node-old", "node-fresh", "node-bad"} {
		if _, found := nodes[name]; !found {
			t.Fatalf("device list nodes = %+v, want %s", nodes, name)
		}
	}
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
	assertDeviceListed(t, page, "node-a", "nvme0")
	list := itemOf(t, page, devicemanager.ItemDeviceList)
	if list.Stale {
		t.Fatal("a fresh projection is marked stale because one record is stale")
	}
	staleItem := itemOf(t, page, devicemanager.ItemFactStaleness)
	if staleItem.Stale {
		t.Fatal("the fact staleness item is marked projection-stale while its fact is fresh")
	}
	stale := fixtures.Entries(t, fixtures.Wire(t, staleItem.Value), "devices")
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

// assertDeviceListed checks the device list still carries an expected node and
// device, so a marker case cannot pass on an empty projection.
func assertDeviceListed(t *testing.T, page pages.Page, node, device string) {
	t.Helper()
	list := itemOf(t, page, devicemanager.ItemDeviceList)
	nodes := fixtures.ByName(t, fixtures.Entries(t, fixtures.Wire(t, list.Value), "nodes"))
	nodeEntry, found := nodes[node]
	if !found {
		t.Fatalf("device list nodes = %+v, want %s", nodes, node)
	}
	devices := fixtures.ByName(t, fixtures.Entries(t, nodeEntry, "devices"))
	if _, found := devices[device]; !found {
		t.Fatalf("node %s devices = %+v, want %s", node, devices, device)
	}
}

// fixtureStale returns the fact staleness entries of one page.
func fixtureStale(t *testing.T, page pages.Page) []map[string]any {
	t.Helper()
	return fixtures.Entries(t, fixtures.Wire(t, itemOf(t, page, devicemanager.ItemFactStaleness).Value), "devices")
}

// assertDeclaredItems requires the page to carry exactly the four items the
// device page declares, each with a value, so a missing summary or alert item
// cannot pass a marker assertion.
func assertDeclaredItems(t *testing.T, page pages.Page) {
	t.Helper()
	want := []string{
		devicemanager.ItemNodeSummary,
		devicemanager.ItemDeviceList,
		devicemanager.ItemLayerAlerts,
		devicemanager.ItemFactStaleness,
	}
	if len(page.Items) != len(want) {
		t.Fatalf("page items = %+v, want the four declared items", page.Items)
	}
	seen := make(map[string]bool, len(page.Items))
	for _, item := range page.Items {
		seen[item.ID] = true
		if item.Value == nil {
			t.Fatalf("item %q carries no value", item.ID)
		}
	}
	for _, id := range want {
		if !seen[id] {
			t.Fatalf("page items = %+v, want %q", page.Items, id)
		}
	}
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
