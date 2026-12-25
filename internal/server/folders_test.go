package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (c *client) putList(path string, body any, want int) []any {
	c.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("PUT", c.ts+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		c.t.Fatalf("PUT %s: want %d, got %d: %s", path, want, resp.StatusCode, raw)
	}
	var out []any
	json.Unmarshal(raw, &out)
	return out
}

func TestUserFoldersAndPrecedence(t *testing.T) {
	ts, token := setup(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)

	root := filepath.Join(t.TempDir(), "data")
	b := admin.do("POST", "/api/v1/storage/backends", map[string]any{"name": "Fileshare", "type": "local", "config": map[string]any{"path": root}}, 201)
	backendID := b["id"].(string)
	g := admin.do("POST", "/api/v1/groups", map[string]any{"name": "Staff", "defaultPerms": []string{"read", "write", "delete"}}, 201)
	groupID := g["id"].(string)
	u := admin.do("POST", "/api/v1/users", map[string]any{"username": "jan", "password": "Sterk-wachtwoord-1", "groupIds": []string{groupID}}, 201)
	userID := u["id"].(string)

	// A share for the group, where Jan personally only gets read.
	sh := admin.do("POST", "/api/v1/shares", map[string]any{
		"name": "Team", "backendId": backendID, "path": "/team",
		"grants": []map[string]any{{"subjectType": "group", "subjectId": groupID, "permissions": nil}},
	}, 201)
	shareID := sh["id"].(string)

	// Personal folder: validation.
	admin.putList("/api/v1/users/"+userID+"/folders", []map[string]any{{"name": "Team", "backendId": backendID, "path": "/x", "permissions": []string{"read"}}}, 400)
	admin.putList("/api/v1/users/"+userID+"/folders", []map[string]any{{"name": "Home", "backendId": backendID, "path": "/../x", "permissions": []string{"read"}}}, 400)
	admin.putList("/api/v1/users/"+userID+"/folders", []map[string]any{{"name": "Home", "backendId": backendID, "path": "/x", "permissions": []string{"write"}}}, 400)
	admin.putList("/api/v1/users/"+userID+"/folders", []map[string]any{
		{"name": "Home", "backendId": backendID, "path": "/a", "permissions": []string{"read"}},
		{"name": "home", "backendId": backendID, "path": "/b", "permissions": []string{"read"}},
	}, 400)

	// Saving creates the folder on the storage right away.
	fs := admin.putList("/api/v1/users/"+userID+"/folders", []map[string]any{{"name": "Home", "backendId": backendID, "path": "/users/jan", "permissions": []string{"read", "write", "delete"}}}, 200)
	if len(fs) != 1 || fs[0].(map[string]any)["backendName"] != "Fileshare" {
		t.Fatalf("folders: %v", fs)
	}
	folderID := fs[0].(map[string]any)["id"].(string)
	if fi, err := os.Stat(filepath.Join(root, "users", "jan")); err != nil || !fi.IsDir() {
		t.Fatalf("folder not created: %v", err)
	}
	// Saving again keeps the id.
	fs = admin.putList("/api/v1/users/"+userID+"/folders", []map[string]any{{"id": folderID, "name": "Home", "backendId": backendID, "path": "/users/jan", "permissions": []string{"read", "write"}}}, 200)
	if fs[0].(map[string]any)["id"] != folderID {
		t.Fatalf("id changed: %v", fs)
	}

	// Direct permission on a share replaces the group permissions.
	admin.putList("/api/v1/shares/"+shareID+"/grants", []map[string]any{
		{"subjectType": "group", "subjectId": groupID, "permissions": nil},
		{"subjectType": "user", "subjectId": userID, "permissions": []string{"read"}},
	}, 200)

	access := admin.list("/api/v1/users/" + userID + "/access")
	got := map[string]map[string]any{}
	for _, a := range access {
		m := a.(map[string]any)
		got[m["name"].(string)] = m
	}
	if got["Home"]["source"] != "folder" || len(got["Home"]["permissions"].([]any)) != 4 { // read,write = list,download,upload,mkdir
		t.Fatalf("home access: %v", got["Home"])
	}
	if got["Team"]["source"] != "user" || len(got["Team"]["permissions"].([]any)) != 2 { // read = list,download
		t.Fatalf("team access: %v", got["Team"])
	}

	// Jan works in his folder through the file API and cannot write to Team.
	jan := newClient(t, ts.URL)
	jan.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "jan", "password": "Sterk-wachtwoord-1"}, 200)
	req, _ := http.NewRequest("PUT", ts.URL+"/api/v1/files/upload?path=/Home/cv.txt", strings.NewReader("hello"))
	resp, _ := jan.c.Do(req)
	if resp.StatusCode != 201 {
		t.Fatalf("upload home: %d", resp.StatusCode)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "users", "jan", "cv.txt")); string(b) != "hello" {
		t.Fatalf("file on storage: %q", b)
	}
	jan.do("POST", "/api/v1/files/delete", map[string]any{"paths": []string{"/Home/cv.txt"}}, 403)
	jan.do("POST", "/api/v1/files/mkdir", map[string]any{"path": "/Team/new"}, 403)

	// Without the direct grant the group permissions apply again.
	admin.putList("/api/v1/shares/"+shareID+"/grants", []map[string]any{{"subjectType": "group", "subjectId": groupID, "permissions": nil}}, 200)
	jan.do("POST", "/api/v1/files/mkdir", map[string]any{"path": "/Team/new"}, 201)
	for _, a := range admin.list("/api/v1/users/" + userID + "/access") {
		if m := a.(map[string]any); m["name"] == "Team" && (m["source"] != "group" || m["groups"].([]any)[0] != "Staff") {
			t.Fatalf("team via group: %v", m)
		}
	}

	// The backend cannot be deleted while a personal folder uses it.
	admin.do("DELETE", "/api/v1/shares/"+shareID, nil, 200)
	admin.do("DELETE", "/api/v1/storage/backends/"+backendID, nil, 409)
	admin.putList("/api/v1/users/"+userID+"/folders", []map[string]any{}, 200)
	admin.do("DELETE", "/api/v1/storage/backends/"+backendID, nil, 200)
}

func TestUserGrantsOverride(t *testing.T) {
	ts, token := setup(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	root := filepath.Join(t.TempDir(), "data")
	b := admin.do("POST", "/api/v1/storage/backends", map[string]any{"name": "Disk", "type": "local", "config": map[string]any{"path": root}}, 201)
	g := admin.do("POST", "/api/v1/groups", map[string]any{"name": "Staff", "defaultPerms": []string{"list", "download", "upload"}}, 201)
	sh := admin.do("POST", "/api/v1/shares", map[string]any{"name": "Team", "backendId": b["id"], "path": "/team",
		"grants": []map[string]any{{"subjectType": "group", "subjectId": g["id"], "permissions": nil}}}, 201)
	shareID := sh["id"].(string)
	u := admin.do("POST", "/api/v1/users", map[string]any{"username": "kim", "password": "Sterk-wachtwoord-1", "groupIds": []string{g["id"].(string)}}, 201)
	userID := u["id"].(string)

	if gs := admin.list("/api/v1/users/" + userID + "/grants"); len(gs) != 0 {
		t.Fatalf("grants: %v", gs)
	}
	admin.putList("/api/v1/users/"+userID+"/grants", []map[string]any{{"shareId": "nope", "permissions": []string{"list"}}}, 400)
	admin.putList("/api/v1/users/"+userID+"/grants", []map[string]any{{"shareId": shareID, "permissions": []string{"list"}}, {"shareId": shareID, "permissions": []string{"list"}}}, 400)

	// Give Kim delete and append on top of what the group offers.
	gs := admin.putList("/api/v1/users/"+userID+"/grants", []map[string]any{{"shareId": shareID, "permissions": []string{"list", "download", "upload", "append", "delete"}}}, 200)
	if len(gs) != 1 || gs[0].(map[string]any)["shareName"] != "Team" || len(gs[0].(map[string]any)["permissions"].([]any)) != 5 {
		t.Fatalf("grants: %v", gs)
	}
	acc := admin.list("/api/v1/users/" + userID + "/access")
	if len(acc) != 1 || acc[0].(map[string]any)["source"] != "user" {
		t.Fatalf("access: %v", acc)
	}
	// The share's own grant list shows the user grant too.
	sv := admin.do("GET", "/api/v1/shares/"+shareID, nil, 200)
	if n := len(sv["grants"].([]any)); n != 2 {
		t.Fatalf("share grants: %v", sv["grants"])
	}

	// An empty list takes the share away, even though the group grants it.
	admin.putList("/api/v1/users/"+userID+"/grants", []map[string]any{{"shareId": shareID, "permissions": []string{}}}, 200)
	if acc := admin.list("/api/v1/users/" + userID + "/access"); len(acc) != 0 {
		t.Fatalf("access after override: %v", acc)
	}
	kim := newClient(t, ts.URL)
	kim.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "kim", "password": "Sterk-wachtwoord-1"}, 200)
	if shares := kim.list("/api/v1/me/shares"); len(shares) != 0 {
		t.Fatalf("kim still sees: %v", shares)
	}

	// Removing the override gives the group's rights back.
	admin.putList("/api/v1/users/"+userID+"/grants", []map[string]any{}, 200)
	acc = admin.list("/api/v1/users/" + userID + "/access")
	if len(acc) != 1 || acc[0].(map[string]any)["source"] != "group" {
		t.Fatalf("access back via group: %v", acc)
	}
}
