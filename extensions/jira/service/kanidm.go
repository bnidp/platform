package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// linkLifetime is how long the link for a sign-in works. The service says it is over a minute later.
const linkLifetime = time.Hour

// kanidm makes links with which a person sets their own credentials. Its account is in Kanidm's service desk: it
// can do that for everybody but the administrators of Kanidm and of the platform.
type kanidm struct {
	api       api
	signInURL string
}

// link returns an address that works once and for linkLifetime.
func (k kanidm) link(ctx context.Context, person string) (string, error) {
	var intent struct {
		Token string `json:"token"`
	}
	path := "/v1/person/" + url.PathEscape(person) + "/_credential/_update_intent/" + strconv.Itoa(int(linkLifetime.Seconds()))
	if err := k.api.call(ctx, "GET", path, "application/json", nil, &intent); err != nil {
		return "", err
	}
	if intent.Token == "" {
		return "", fmt.Errorf("kanidm: the answer to GET %s has no token", path)
	}
	return k.signInURL + "/ui/reset?token=" + url.QueryEscape(intent.Token), nil
}

// credentials is a digest that changes when the person sets a password or a passkey. Kanidm shows the service
// desk the number of a password and the names of passkeys, never what they are.
func (k kanidm) credentials(ctx context.Context, person string) (string, error) {
	path := "/v1/person/" + url.PathEscape(person)
	var entry *struct {
		Attrs map[string][]string `json:"attrs"`
	}
	if err := k.api.call(ctx, "GET", path, "application/json", nil, &entry); err != nil {
		return "", err
	}
	if entry == nil { // how Kanidm says that there is nobody
		return "", &apiError{api: k.api.name, method: "GET", path: path, status: 404}
	}
	var status struct {
		Creds []struct {
			UUID string `json:"uuid"`
		} `json:"creds"`
	}
	if err := k.api.call(ctx, "GET", path+"/_credential/_status", "application/json", nil, &status); err != nil {
		return "", err
	}
	seen, err := json.Marshal([]any{status.Creds, entry.Attrs["passkeys"], entry.Attrs["attested_passkeys"]})
	if err != nil {
		return "", fmt.Errorf("kanidm: encode the credentials: %w", err)
	}
	sum := sha256.Sum256(seen)
	return hex.EncodeToString(sum[:8]), nil
}
