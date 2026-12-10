// Package readonly verifies the read-only boundary at the HTTP surface: both
// device-page read routes refuse write methods with the control-plane envelope
// and the page read-only code before any session is resolved, while reads keep
// their success shape and the projection stays unchanged. The routes and refusal
// belong to the host, so this case runs here and does not count toward the unit
// rate (DEVICE-AC-7, DEVICE-TC-11, KOSD-AC-81, KOSD-TC-181).
package readonly

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tsic404/kosd/pkg/controlplane"
	"github.com/tsic404/kosd/pkg/identity"
	"github.com/tsic404/kosd/pkg/pages"

	"github.com/tsic404/kos-devicemanager/pkg/devicemanager"
	"github.com/tsic404/kos-devicemanager/tests/integration/fixtures"
)

const (
	ownerName     = "owner"
	ownerPassword = "owner-password-1"
)

// response is one answer of the composed control-plane surface.
type response struct {
	status int
	header http.Header
	body   []byte
}

func call(t *testing.T, base, method, path, token string) response {
	t.Helper()
	request, err := http.NewRequest(method, base+path, nil)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, path, err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		t.Fatalf("read %s %s: %v", method, path, err)
	}
	return response{status: answer.StatusCode, header: answer.Header.Clone(), body: body}
}

func decode(t *testing.T, body []byte) map[string]any {
	t.Helper()
	decoded := map[string]any{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return decoded
}

// envelope is one control-plane answer carrying the error object (KOSD-C-12).
type envelope struct {
	Error *controlplane.Error `json:"error"`
}

func failure(t *testing.T, answer response) *controlplane.Error {
	t.Helper()
	decoded := envelope{}
	if err := json.Unmarshal(answer.body, &decoded); err != nil {
		t.Fatalf("decode %q: %v", answer.body, err)
	}
	if decoded.Error == nil {
		t.Fatalf("answer carries no error object: %q", answer.body)
	}
	return decoded.Error
}

// rawBool reads one boolean field of the response error object. A missing field
// or a non-boolean value fails the case: the envelope contract names the field
// (KOSD-C-12).
func rawBool(t *testing.T, answer response, key string) bool {
	t.Helper()
	carried, ok := decode(t, answer.body)["error"].(map[string]any)
	if !ok {
		t.Fatalf("answer carries no error object: %q", answer.body)
	}
	raw, found := carried[key]
	if !found {
		t.Fatalf("error envelope carries no %q field: %q", key, answer.body)
	}
	flag, ok := raw.(bool)
	if !ok {
		t.Fatalf("error envelope field %q = %T, want a boolean", key, raw)
	}
	return flag
}

// surface composes the page shell behind the account middleware with the
// refusal mounted in front, as the control plane serves it: a page write is
// refused before the session is resolved.
func surface(t *testing.T, cluster *fixtures.Cluster, now func() time.Time) (*httptest.Server, string) {
	t.Helper()
	assessment := fixtures.Install(t, fixtures.Component{
		Name:        "kos-devicemanager",
		Declaration: devicemanager.Declaration(),
	})
	shell := fixtures.Shell(assessment, &devicemanager.Readings{Dynamic: cluster.Dynamic, Now: now}, now)

	store, err := identity.Open(context.Background(), identity.OpenOptions{
		Path: filepath.Join(t.TempDir(), "kos.db"),
		Now:  now,
	})
	if err != nil {
		t.Fatalf("open the account store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	accounts := identity.New(store, identity.Config{Now: now})
	bootstrap, err := accounts.BootstrapOwner(context.Background(), ownerName)
	if err != nil {
		t.Fatalf("bootstrap the owner: %v", err)
	}
	login, err := accounts.Login(context.Background(), ownerName, bootstrap.OneTimePassword)
	if err != nil {
		t.Fatalf("sign in the owner: %v", err)
	}
	if err := accounts.ChangePassword(context.Background(), login.Token, bootstrap.OneTimePassword, ownerPassword); err != nil {
		t.Fatalf("replace the one-time password: %v", err)
	}

	pageAPI := pages.NewAPI(shell)
	handler := pageAPI.RefuseWrites(identity.NewAPI(accounts).Handler(pageAPI.Handler()))
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server, login.Token
}

func TestPageReadRoutes__RefuseWriteMethodsWithTheReadOnlyEnvelope(t *testing.T) {
	collected := time.Date(2026, 3, 1, 11, 58, 0, 0, time.UTC)
	cluster := fixtures.Start()
	cluster.Node(t, "node-a")
	cluster.Collected(t, "node-a", &collected, fixtures.Device{Name: "gpu0", Serial: "G-1", Model: "A100", Kind: "gpu"})

	readAt := collected.Add(30 * time.Second)
	now := func() time.Time { return readAt }
	server, token := surface(t, cluster, now)

	readPaths := []string{"/api/v1/pages", "/api/v1/pages/" + devicemanager.PageDevices}
	before := map[string]map[string]any{}
	for _, path := range readPaths {
		answer := call(t, server.URL, http.MethodGet, path, token)
		if answer.status != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, answer.status, answer.body)
		}
		before[path] = decode(t, answer.body)
	}
	assertReadShape(t, before["/api/v1/pages/"+devicemanager.PageDevices])
	objects := cluster.Snapshot(t)

	for _, path := range readPaths {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			anonymous := call(t, server.URL, method, path, "")
			authenticated := call(t, server.URL, method, path, token)
			for name, answer := range map[string]response{"unauthenticated": anonymous, "authenticated": authenticated} {
				assertRefusal(t, name, method, path, answer)
			}
			if !bytes.Equal(anonymous.body, authenticated.body) {
				t.Fatalf("%s %s answer changed with the session:\n%s\n%s", method, path, anonymous.body, authenticated.body)
			}
		}
	}

	for path, want := range before {
		answer := call(t, server.URL, http.MethodGet, path, token)
		if answer.status != http.StatusOK {
			t.Fatalf("GET %s after the refused writes = %d %s", path, answer.status, answer.body)
		}
		if got := decode(t, answer.body); !reflect.DeepEqual(got, want) {
			t.Fatalf("the page projection at %s changed after the refused writes", path)
		}
	}
	if !fixtures.SameSnapshot(cluster.Snapshot(t), objects) {
		t.Fatal("the cluster objects or markers changed after the refused writes")
	}

	anonymousRead := call(t, server.URL, http.MethodGet, readPaths[1], "")
	if anonymousRead.status != http.StatusUnauthorized {
		t.Fatalf("GET %s without a session = %d %s, want the unchanged session gate", readPaths[1], anonymousRead.status, anonymousRead.body)
	}
	if code := failure(t, anonymousRead).Code; code != controlplane.CodeUnauthenticated {
		t.Fatalf("the session gate code = %q, want %q", code, controlplane.CodeUnauthenticated)
	}
}

// assertReadShape checks the single device page still reads as the read-only
// page it declares, so the refusal did not change the success shape.
func assertReadShape(t *testing.T, page map[string]any) {
	t.Helper()
	if !fixtures.Bool(t, page, "readOnly") {
		t.Fatalf("the device page does not state it is read-only: %+v", page)
	}
	if reason := fixtures.String(t, page, "readOnlyReason"); reason != devicemanager.ReadOnlyReason {
		t.Fatalf("the device page reason = %q, want %q", reason, devicemanager.ReadOnlyReason)
	}
	if items := fixtures.Entries(t, page, "items"); len(items) == 0 {
		t.Fatal("the device page carries no item")
	}
}

// assertRefusal checks one write answer: the method-not-allowed transport state,
// the allowed methods, the error envelope, the page read-only code distinct from
// the cluster read-only code, the user-action flag the refusal requires, and the
// message naming the reason (KOSD-C-12, KOSD-C-89).
func assertRefusal(t *testing.T, caller, method, path string, answer response) {
	t.Helper()
	if answer.status != http.StatusMethodNotAllowed {
		t.Fatalf("%s %s %s = %d %s", caller, method, path, answer.status, answer.body)
	}
	if allow := answer.header.Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("%s %s %s Allow = %q, want GET, HEAD", caller, method, path, allow)
	}
	if contentType := answer.header.Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("%s %s %s Content-Type = %q, want application/json", caller, method, path, contentType)
	}
	carried := failure(t, answer)
	if carried.Code != controlplane.CodePageReadOnly {
		t.Fatalf("%s %s %s code = %q, want %q", caller, method, path, carried.Code, controlplane.CodePageReadOnly)
	}
	if carried.Code == controlplane.CodeReadOnly {
		t.Fatalf("%s %s %s code = %q, want a code distinct from the degraded cluster read-only code", caller, method, path, carried.Code)
	}
	if carried.Stage != controlplane.StageValidate {
		t.Fatalf("%s %s %s stage = %q, want %q", caller, method, path, carried.Stage, controlplane.StageValidate)
	}
	if rawBool(t, answer, "retryable") {
		t.Fatalf("%s %s %s is marked retryable", caller, method, path)
	}
	if !carried.RequiresUserAction {
		t.Fatalf("%s %s %s does not ask the user to act on the read-only refusal", caller, method, path)
	}
	if carried.SideEffects != controlplane.SideEffectsNone {
		t.Fatalf("%s %s %s sideEffects = %q, want %q", caller, method, path, carried.SideEffects, controlplane.SideEffectsNone)
	}
	message := carried.Message
	if path == "/api/v1/pages" {
		if !strings.Contains(message, "页面读取面只读") {
			t.Fatalf("%s %s %s message = %q, want the page-read surface wording", caller, method, path, message)
		}
		return
	}
	if !strings.Contains(message, devicemanager.ReadOnlyReason) {
		t.Fatalf("%s %s %s message = %q, want the declared read-only reason %q", caller, method, path, message, devicemanager.ReadOnlyReason)
	}
}
