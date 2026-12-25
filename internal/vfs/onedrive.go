package vfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// Endpoints, replaced in tests.
var (
	graphURL       = "https://graph.microsoft.com/v1.0"
	entraURL       = "https://login.microsoftonline.com"
	dropboxAuthURL = "https://api.dropboxapi.com/oauth2/token"
)

var cloudHTTP = &http.Client{Timeout: 30 * time.Second}

// findDrive looks up the drive of a user or a SharePoint document library.
func findDrive(ctx context.Context, c BackendConfig) (id, kind string, err error) {
	cc := clientcredentials.Config{
		ClientID: c.ClientID, ClientSecret: c.ClientSecret,
		TokenURL: entraURL + "/" + url.PathEscape(c.TenantID) + "/oauth2/v2.0/token",
		Scopes:   []string{"https://graph.microsoft.com/.default"},
	}
	cl := cc.Client(context.WithValue(ctx, oauth2.HTTPClient, cloudHTTP))
	get := func(p string, out any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, graphURL+p, nil)
		if err != nil {
			return err
		}
		res, err := cl.Do(req)
		if err != nil {
			var re *oauth2.RetrieveError
			if errors.As(err, &re) {
				line, _, _ := strings.Cut(re.ErrorDescription, "\n")
				return fmt.Errorf("Microsoft refused the app registration: %s", strings.TrimSpace(line))
			}
			return fmt.Errorf("Microsoft Graph: %w", err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		if err != nil {
			return err
		}
		switch res.StatusCode {
		case http.StatusOK:
			return json.Unmarshal(body, out)
		case http.StatusUnauthorized, http.StatusForbidden:
			return errors.New("the app registration may not open this drive: add the application permission Files.ReadWrite.All (OneDrive) or Sites.ReadWrite.All (SharePoint) and grant admin consent")
		case http.StatusNotFound:
			return errDriveNotFound
		}
		var ge struct {
			Error struct{ Message string }
		}
		_ = json.Unmarshal(body, &ge)
		return fmt.Errorf("Microsoft Graph answered %d: %s", res.StatusCode, ge.Error.Message)
	}
	type drive struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		DriveType string `json:"driveType"`
	}
	var d drive
	if c.DriveKind == "user" {
		if err := get("/users/"+url.PathEscape(c.DriveUser)+"/drive?$select=id,name,driveType", &d); errors.Is(err, errDriveNotFound) {
			return "", "", fmt.Errorf("%s has no OneDrive (no licence, or never opened)", c.DriveUser)
		} else if err != nil {
			return "", "", err
		}
		return d.ID, d.DriveType, nil
	}
	u, err := url.Parse(c.SiteURL)
	if err != nil {
		return "", "", err
	}
	site := "/sites/" + url.PathEscape(u.Host)
	if p := strings.Trim(u.EscapedPath(), "/"); p != "" {
		site += ":/" + p
	}
	var s struct {
		ID string `json:"id"`
	}
	if err := get(site+"?$select=id", &s); errors.Is(err, errDriveNotFound) {
		return "", "", errors.New("the SharePoint site was not found; enter the address of the site itself, without a library or page")
	} else if err != nil {
		return "", "", err
	}
	if c.Library == "" {
		if err := get("/sites/"+url.PathEscape(s.ID)+"/drive?$select=id,name,driveType", &d); err != nil {
			return "", "", err
		}
		return d.ID, d.DriveType, nil
	}
	var l struct {
		Value []drive `json:"value"`
	}
	if err := get("/sites/"+url.PathEscape(s.ID)+"/drives?$select=id,name,driveType", &l); err != nil {
		return "", "", err
	}
	names := make([]string, 0, len(l.Value))
	for _, d := range l.Value {
		if strings.EqualFold(d.Name, c.Library) {
			return d.ID, d.DriveType, nil
		}
		names = append(names, d.Name)
	}
	return "", "", fmt.Errorf("the site has no document library %q; it has: %s", c.Library, strings.Join(names, ", "))
}

var errDriveNotFound = errors.New("not found on Microsoft 365")

// DropboxToken exchanges the code an administrator got from Dropbox for a
// token (JSON) that keeps working.
func DropboxToken(ctx context.Context, appKey, appSecret, code string) (string, error) {
	conf := oauth2.Config{ClientID: appKey, ClientSecret: appSecret, Endpoint: oauth2.Endpoint{TokenURL: dropboxAuthURL, AuthStyle: oauth2.AuthStyleInParams}}
	tok, err := conf.Exchange(context.WithValue(ctx, oauth2.HTTPClient, cloudHTTP), strings.TrimSpace(code))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			return "", fmt.Errorf("Dropbox refused the code: %s", strings.TrimSpace(re.ErrorCode+" "+re.ErrorDescription))
		}
		return "", fmt.Errorf("Dropbox: %w", err)
	}
	if tok.RefreshToken == "" {
		return "", errors.New("Dropbox gave no lasting access; open the link from this page again and use the new code")
	}
	// The account tells a reconnect from a move to another account.
	account, _ := tok.Extra("account_id").(string)
	b, err := json.Marshal(struct {
		*oauth2.Token
		Account string `json:"account_id,omitempty"`
	}{tok, account})
	return string(b), err
}
