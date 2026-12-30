package request

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Approval says why a change may be merged. It never names a person: orders end up in public logs.
type Approval string

const (
	ByPlatformTeam Approval = "platform-team"
	ByTeamMember   Approval = "team-member" // an admin of the team, only for OwnApps
)

// Order is a request that may be merged. The workflow believes it because of the signature, not because of the
// GitHub token that brought it: who steals only that token can order nothing.
type Order struct {
	Issue    string    `json:"issue"`
	ID       string    `json:"id"`
	Issued   time.Time `json:"issued"`
	Approval Approval  `json:"approval"`
	Request  Request   `json:"request"`
}

// OrderLifetime bounds how long a published order can be sent again. A run may wait for a runner.
const OrderLifetime = time.Hour

const orderContext = "bnidp catalog order v1\n"

var issueKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,19}-[1-9][0-9]{0,9}$`)

// Digest names an order. The number, which the service counts for every ticket, makes the same request again another one.
func Digest(issue string, r Request, number int) (string, error) {
	content, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("encode the request of %s: %w", issue, err)
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\n%d\n%s", issue, number, content))
	return hex.EncodeToString(sum[:6]), nil
}

// Sign returns the order and its signature, both in base64.
func Sign(order Order, key ed25519.PrivateKey) (string, string, error) {
	content, err := json.Marshal(order)
	if err != nil {
		return "", "", fmt.Errorf("encode the order for %s: %w", order.Issue, err)
	}
	signature := ed25519.Sign(key, append([]byte(orderContext), content...))
	return base64.StdEncoding.EncodeToString(content), base64.StdEncoding.EncodeToString(signature), nil
}

// Open returns the order when the service signed it a short time ago, and the catalog still allows it.
func Open(encoded, signature string, key ed25519.PublicKey, now time.Time, catalog []Team) (Order, error) {
	content, contentErr := base64.StdEncoding.DecodeString(encoded)
	signed, signedErr := base64.StdEncoding.DecodeString(signature)
	if err := errors.Join(contentErr, signedErr); err != nil {
		return Order{}, fmt.Errorf("the order is not base64: %w", err)
	}
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, append([]byte(orderContext), content...), signed) {
		return Order{}, errors.New("the order is not signed by the service in the cluster")
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	var order Order
	if err := decoder.Decode(&order); err != nil {
		return Order{}, fmt.Errorf("decode the order: %w", err)
	}
	if age := now.Sub(order.Issued); age > OrderLifetime || age < -5*time.Minute {
		return Order{}, fmt.Errorf("the order was issued at %s, which is not within the last %s", order.Issued.Format(time.RFC3339), OrderLifetime)
	}
	if !issueKey.MatchString(order.Issue) {
		return Order{}, errors.New("the order names no Jira issue")
	}
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(order.ID) {
		return Order{}, errors.New("the order has no identifier")
	}
	if err := Check(order.Request, catalog); err != nil {
		return Order{}, err
	}
	switch order.Approval {
	case ByPlatformTeam:
	case ByTeamMember:
		if !OwnApps(order.Request, catalog) {
			return Order{}, errors.New("this change needs the approval of the platform team")
		}
	default:
		return Order{}, errors.New("the order carries no approval")
	}
	return order, nil
}
