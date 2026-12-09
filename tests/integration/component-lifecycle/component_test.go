// Package component verifies the host composition the device page depends on:
// while its component runs the page is listed and readable, a disable request
// withdraws the entry and refuses the direct read with a user-facing reason
// without touching the readings, and re-enabling restores the page. The registry
// and refusal are the host's, so this case runs here instead of the unit rate
// (DEVICE-AC-1, DEVICE-TC-2, DASH-C-22).
package component

import (
	"context"
	"testing"
	"time"

	"github.com/tsic404/kosd/pkg/controlplane"
	"github.com/tsic404/kosd/pkg/extension"
	"github.com/tsic404/kosd/pkg/extension/kosupdater"
	"github.com/tsic404/kosd/pkg/identity"
	"github.com/tsic404/kosd/pkg/pages"
	"github.com/tsic404/kosd/pkg/write"

	"github.com/tsic404/kos-devicemanager/pkg/devicemanager"
	"github.com/tsic404/kos-devicemanager/tests/integration/fixtures"
)

// fixedReadings answers every item with one observation so the enabled page is
// readable without a cluster.
type fixedReadings struct{ observedAt time.Time }

func (r fixedReadings) Read(context.Context, identity.Session, extension.PageItem) (pages.Reading, *controlplane.Error) {
	return pages.Reading{Value: "value", ObservedAt: r.observedAt}, nil
}

// refusingReadings fails the case if a withdrawn page reaches its source.
type refusingReadings struct{ t *testing.T }

func (r refusingReadings) Read(context.Context, identity.Session, extension.PageItem) (pages.Reading, *controlplane.Error) {
	r.t.Fatal("the shell resolved an item of a withdrawn page")
	return pages.Reading{}, nil
}

func TestDevicePage__FollowsItsComponentThroughDisableAndReEnable(t *testing.T) {
	now := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	session := fixtures.Session(write.RoleOwner)
	device := fixtures.Component{Name: "kos-devicemanager", Declaration: devicemanager.Declaration()}
	updater := fixtures.Component{Name: "kos-updater", Declaration: kosupdater.Declaration()}

	enabled := fixtures.Install(t, device, updater)
	shell := fixtures.Shell(enabled, fixedReadings{observedAt: now}, clock)
	before := fixtures.PageIDs(shell, write.RoleOwner)
	if !fixtures.Contains(before, devicemanager.PageDevices) || !fixtures.Contains(before, kosupdater.PageComponents) {
		t.Fatalf("listed pages before disable = %v, want the device and component pages", before)
	}
	if _, failure := shell.Read(context.Background(), session, devicemanager.PageDevices); failure != nil {
		t.Fatalf("the enabled device page is unreadable: %+v", failure)
	}

	disabledDevice := device
	disabledDevice.IsDisabled = true
	disabled := fixtures.Install(t, disabledDevice, updater)
	withdrawn := fixtures.Shell(disabled, refusingReadings{t: t}, clock)

	after := fixtures.PageIDs(withdrawn, write.RoleOwner)
	if fixtures.Contains(after, devicemanager.PageDevices) {
		t.Fatalf("pages after disable = %v, want no device page", after)
	}
	if want := fixtures.Without(before, devicemanager.PageDevices); !fixtures.EqualStrings(after, want) {
		t.Fatalf("pages after disable = %v, want the other product's pages unchanged at %v", after, want)
	}
	_, failure := withdrawn.Read(context.Background(), session, devicemanager.PageDevices)
	if failure == nil {
		t.Fatal("the direct read of a withdrawn page succeeded")
	}
	if failure.Code != controlplane.CodeNotFound {
		t.Fatalf("direct read refused with %q, want %q", failure.Code, controlplane.CodeNotFound)
	}
	if failure.Message == "" || failure.Stage != controlplane.StageRead {
		t.Fatalf("refusal carries no user-facing reason or stage: %+v", failure)
	}

	reenabled := fixtures.Install(t, device, updater)
	shell = fixtures.Shell(reenabled, fixedReadings{observedAt: now}, clock)
	if restored := fixtures.PageIDs(shell, write.RoleOwner); !fixtures.EqualStrings(restored, before) {
		t.Fatalf("pages after re-enabling = %v, want %v", restored, before)
	}
	if _, failure := shell.Read(context.Background(), session, devicemanager.PageDevices); failure != nil {
		t.Fatalf("the re-enabled device page is unreadable: %+v", failure)
	}
}
