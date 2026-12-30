package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/bnidp/platform/extensions/jira/request"
)

// propertyKey is the issue property with the state of a ticket. The pod keeps nothing: it may stop at any point.
const propertyKey = "bnidp-platform"

const stateContext = "bnidp ticket state v1\n"

type phase string

const (
	phaseNew      phase = ""
	phaseFix      phase = "fix"      // the form is wrong
	phaseWaiting  phase = "waiting"  // for the platform team
	phaseRunning  phase = "running"  // the workflow has the order
	phaseApplying phase = "applying" // merged, the cluster is at it
	phaseFailed   phase = "failed"
	phaseDone     phase = "done"
	phaseRejected phase = "rejected"
	phaseClosed   phase = "closed" // somebody changed the state: nothing works here any more
	phaseLink     phase = "link"   // a sign-in ticket with a link that works
)

// pending is the one request a ticket is busy with.
type pending struct {
	Request     request.Request  `json:"request"`
	Requester   string           `json:"requester"`
	FromForm    bool             `json:"fromForm"`
	Cause       int64            `json:"cause"` // the comment that asked for it, 0 for the form
	Plan        int64            `json:"plan"`  // the comment that shows it: an approval must come later
	Approval    request.Approval `json:"approval"`
	ID          string           `json:"id"`
	Started     time.Time        `json:"started"`
	Ordered     time.Time        `json:"ordered"`
	PullRequest string           `json:"pullRequest"`
	SlowTold    bool             `json:"slowTold"`
}

// signIn is the state of a sign-in ticket.
type signIn struct {
	Person  string    `json:"person"`
	Comment string    `json:"comment"`
	Expires time.Time `json:"expires"`
	Before  string    `json:"before"` // digest of the credentials when the link was made
}

type state struct {
	Seen    int64            `json:"seen"` // the last comment that was handled
	Form    string           `json:"form"` // digest of the form that was read last
	Phase   phase            `json:"phase"`
	Team    string           `json:"team"`
	Orders  int              `json:"orders"` // sent so far: the same request again is another order
	Pending *pending         `json:"pending,omitempty"`
	Greet   []request.Member `json:"greet,omitempty"` // new people who still need their sign-in ticket
	SignIn  *signIn          `json:"signIn,omitempty"`
}

// sealed is a state as Jira keeps it. Whoever may edit a ticket may write its properties, so it is signed, for
// this one ticket.
type sealed struct {
	State     string `json:"state"`
	Signature string `json:"signature"`
}

var errForgedState = errors.New("the state of this ticket is not signed by the service")

func signedText(issueID, content string) []byte {
	return []byte(stateContext + issueID + "\n" + content)
}

func sealState(issueID string, s state, key ed25519.PrivateKey) (sealed, error) {
	content, err := json.Marshal(s)
	if err != nil {
		return sealed{}, fmt.Errorf("encode the state: %w", err)
	}
	signature := ed25519.Sign(key, signedText(issueID, string(content)))
	return sealed{State: string(content), Signature: base64.StdEncoding.EncodeToString(signature)}, nil
}

func openState(issueID string, s sealed, key ed25519.PublicKey) (state, error) {
	signature, err := base64.StdEncoding.DecodeString(s.Signature)
	if err != nil || !ed25519.Verify(key, signedText(issueID, s.State), signature) {
		return state{}, errForgedState
	}
	var opened state
	if err := json.Unmarshal([]byte(s.State), &opened); err != nil {
		return state{}, fmt.Errorf("decode the state: %w", err)
	}
	return opened, nil
}
