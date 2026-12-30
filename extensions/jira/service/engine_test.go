package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bnidp/platform/extensions/jira/jira"
	"github.com/bnidp/platform/extensions/jira/request"
)

const (
	typeNewTeam = "Platform: new team"
	typeAddApp  = "Platform: add app"
)

func teamForm() form {
	people := jira.Document(jira.Paragraph(jira.Text("frank, Frank Example, admin, frank-gh, "), jira.Mention("712020:frank-0000")))
	return form{Team: "search", Description: "Search team", Members: &people, App: "finder", Repository: "New, from go-app-template"}
}

func appForm(team, name string) form {
	return form{Team: team, App: name, Repository: "New, from go-app-template"}
}

func (w *world) want(on *fakeIssue, status string, orders int, said string) {
	w.t.Helper()
	if on.status != status || len(w.orders) != orders || !strings.Contains(w.last(on), said) {
		w.t.Fatalf("got status %q, %d orders and %s; want %q, %d and %q", on.status, len(w.orders), w.last(on), status, orders, said)
	}
}

func TestNewTeamFromTicketToSignIn(t *testing.T) {
	w := newWorld(t)
	ticket := w.open(dave, typeNewTeam, teamForm())
	w.step(ticket)
	w.want(ticket, jira.StatusWaiting, 0, "/approve")
	w.step(ticket)
	if len(ticket.comments) != 1 {
		t.Fatalf("the plan was shown again: %d comments", len(ticket.comments))
	}
	w.write(ticket, approver, "/approve")
	w.step(ticket) // orders
	w.want(ticket, jira.StatusProgress, 1, "Approved")
	if order := w.opened(); order.Approval != request.ByPlatformTeam || order.Request.Team != "search" {
		t.Fatalf("ordered %+v", order)
	}
	w.step(ticket) // finds the run; the cluster is not ready
	w.want(ticket, jira.StatusProgress, 1, "a pull request")
	w.now = w.now.Add(31 * time.Minute)
	w.step(ticket)
	w.want(ticket, jira.StatusProgress, 1, "not everything is there after 30 minutes")
	w.ready = true
	w.step(ticket)
	w.want(ticket, jira.StatusDone, 1, "gets a ticket with the link")

	if len(w.issues) != 2 {
		t.Fatalf("%d tickets, want one more for the sign-in", len(w.issues))
	}
	login := w.issues[1]
	if login.assignee != "712020:frank-0000" || login.level != jira.LevelPerson {
		t.Fatalf("sign-in ticket for %q with level %q", login.assignee, login.level)
	}
	w.want(login, jira.StatusProgress, 1, secretLink)
	if strings.Contains(strings.Join(w.posted, "\n"), secretLink) {
		t.Error("a new comment had the link, so a mail has it too")
	}
	w.password = "chosen"
	w.step(login)
	w.want(login, jira.StatusDone, 1, "The link was used")
	if content := text(login.comments[0].Body); strings.Contains(content, secretLink) {
		t.Errorf("the link is still there: %s", content)
	}
}

func TestWhoMayApprove(t *testing.T) {
	for name, test := range map[string]struct {
		creator, author string
		self            bool
		orders          int
		said            string
	}{
		"the platform team":               {dave, approver, false, 1, "Approved"},
		"a stranger":                      {dave, "712020:stranger-0", false, 0, "Only the platform team"},
		"the one who asked":               {dave, dave, false, 0, "Only the platform team"},
		"an approver, for himself":        {approver, approver, false, 0, "Nobody approves their own request"},
		"the same in a one-person lab":    {approver, approver, true, 1, "Approved"},
		"a stranger in a one-person lab":  {dave, dave, true, 0, "Only the platform team"},
		"an app that is an administrator": {dave, app, false, 0, "/approve or /reject"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.self = test.self
			ticket := w.open(test.creator, typeNewTeam, teamForm())
			w.step(ticket)
			w.write(ticket, test.author, "/approve")
			if test.author == app {
				w.step(ticket)
				if len(w.orders) != 0 {
					t.Fatal("an app approved")
				}
				return
			}
			w.step(ticket)
			if len(w.orders) != test.orders || !strings.Contains(w.last(ticket), test.said) {
				t.Errorf("%d orders, said %s", len(w.orders), w.last(ticket))
			}
		})
	}
}

func TestApprovalIsForWhatWasShown(t *testing.T) {
	w := newWorld(t)
	ticket := w.open(dave, typeNewTeam, teamForm())
	w.step(ticket)
	ticket.form.Team = "searching" // while the approver is writing
	w.write(ticket, approver, "/approve")
	w.step(ticket)
	w.want(ticket, jira.StatusWaiting, 0, "has changed since")
	ticket.form.Team = "search" // back again: shown again
	w.step(ticket)
	w.want(ticket, jira.StatusWaiting, 0, "team search")
	w.write(ticket, approver, "/approve")
	w.step(ticket)
	w.want(ticket, jira.StatusProgress, 1, "Approved")
	ticket.form.Team = "other"
	w.step(ticket)
	if len(w.orders) != 1 {
		t.Error("a change of the form after the approval ordered something")
	}
}

func TestOldStateIsPutBack(t *testing.T) {
	t.Run("to move an approval to another request", func(t *testing.T) {
		w := newWorld(t)
		ticket := w.open(dave, typeNewTeam, teamForm())
		ticket.form.Team = "harmful"
		w.step(ticket)
		kept := ticket.property
		ticket.form.Team = "harmless"
		w.step(ticket)
		w.write(ticket, approver, "/approve")
		ticket.property, ticket.form.Team = kept, "harmful"
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 0, "team harmful")
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 0, "team harmful")
		w.write(ticket, approver, "/approve")
		w.step(ticket)
		w.want(ticket, jira.StatusProgress, 1, "Approved")
	})
	t.Run("to carry out an approved request again", func(t *testing.T) {
		w := newWorld(t)
		w.ready = true
		ticket := w.open(dave, typeAddApp, appForm("payments", "refunds"))
		w.step(ticket)
		kept := ticket.property
		w.write(ticket, approver, "/approve")
		w.step(ticket)
		w.step(ticket)
		w.want(ticket, jira.StatusDone, 1, "Done")
		w.catalog[0].Apps = w.catalog[0].Apps[:1] // the platform team removed it later
		w.runs = nil
		ticket.property = kept
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 1, "+ app refunds")
	})
	t.Run("not when the pod stopped right after the approval", func(t *testing.T) {
		w := newWorld(t)
		ticket := w.open(dave, typeNewTeam, teamForm())
		w.step(ticket)
		kept := ticket.property
		w.write(ticket, approver, "/approve")
		w.comment(ticket, bot, jira.Document(jira.Paragraph(jira.Text("Approved. The change is on its way."))))
		ticket.property = kept
		w.step(ticket)
		w.want(ticket, jira.StatusProgress, 1, "Approved")
	})
}

func TestEditedAndForged(t *testing.T) {
	t.Run("a comment that somebody else edited", func(t *testing.T) {
		w := newWorld(t)
		ticket := w.open(dave, typeNewTeam, teamForm())
		w.step(ticket)
		w.write(ticket, approver, "/approve").UpdateAuthor.AccountID = dave
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 0, "does not count")
	})
	t.Run("a state that somebody else wrote", func(t *testing.T) {
		w := newWorld(t)
		ticket := w.open(dave, typeNewTeam, teamForm())
		w.step(ticket)
		var kept sealed
		if err := json.Unmarshal(ticket.property, &kept); err != nil {
			t.Fatal(err)
		}
		kept.State = strings.Replace(kept.State, `"waiting"`, `"running"`, 1)
		forged, err := json.Marshal(kept)
		if err != nil {
			t.Fatal(err)
		}
		ticket.property = forged
		w.step(ticket)
		w.want(ticket, jira.StatusRejected, 0, "Nothing works here any more")
		w.write(ticket, approver, "/approve")
		w.step(ticket)
		if len(w.orders) != 0 {
			t.Error("a closed ticket ordered something")
		}
	})
	t.Run("the state of another ticket", func(t *testing.T) {
		w := newWorld(t)
		first, second := w.open(dave, typeNewTeam, teamForm()), w.open(dave, typeNewTeam, teamForm())
		w.step(first)
		w.step(second)
		second.property = first.property
		w.step(second)
		w.want(second, jira.StatusRejected, 0, "Nothing works here any more")
	})
	t.Run("a state that was removed", func(t *testing.T) {
		w := newWorld(t)
		ticket := w.open(dave, typeNewTeam, teamForm())
		w.step(ticket)
		w.write(ticket, approver, "/approve")
		ticket.property = nil
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 0, "/approve or /reject")
	})
}

func TestCommandsOfATeam(t *testing.T) {
	done := func(w *world) *fakeIssue {
		w.ready = true
		ticket := w.open(carol, typeAddApp, appForm("payments", "refunds"))
		w.step(ticket)
		w.want(ticket, jira.StatusProgress, 1, "nobody has to approve it")
		if w.opened().Approval != request.ByTeamMember {
			w.t.Fatalf("approval %q", w.opened().Approval)
		}
		w.step(ticket)
		w.want(ticket, jira.StatusDone, 1, "refunds-staging.lab.localhost")
		return ticket
	}
	t.Run("a member goes on in the same ticket", func(t *testing.T) {
		w := newWorld(t)
		ticket := done(w)
		w.write(ticket, carol, "/remove-app refunds")
		w.step(ticket)
		w.want(ticket, jira.StatusProgress, 2, "- app refunds")
		w.step(ticket)
		w.write(ticket, carol, "/add-app refunds go-app-template")
		first := w.opened().ID
		w.step(ticket)
		w.want(ticket, jira.StatusProgress, 3, "+ app refunds")
		if w.opened().ID == first {
			t.Error("the same request again has the same identifier")
		}
	})
	t.Run("a role changes, and changes what its person may do", func(t *testing.T) {
		w := newWorld(t)
		ticket := done(w)
		w.comment(ticket, carol, jira.Document(jira.Paragraph(jira.Text("/add-person gina, Gina, admin, -, "), jira.Mention(gina))))
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 1, "role: admin")
		w.write(ticket, approver, "/approve")
		w.step(ticket)
		w.step(ticket)
		w.want(ticket, jira.StatusDone, 2, "+ person gina")
		w.write(ticket, gina, "/set-role carol viewer")
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 2, "~ person carol: role viewer")
		w.write(ticket, approver, "/approve")
		w.ready = false
		w.step(ticket)
		w.step(ticket)
		w.want(ticket, jira.StatusProgress, 3, "a pull request")
		w.ready = true
		w.step(ticket)
		w.want(ticket, jira.StatusDone, 3, "counts from the next sign-in")
		w.write(ticket, carol, "/remove-app ledger")
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 3, "has to approve")
		w.write(ticket, approver, "/reject not now")
		w.step(ticket)
		w.write(ticket, gina, "/set-role gina viewer")
		w.step(ticket)
		w.want(ticket, jira.StatusRejected, 3, "at least one admin")
	})
	t.Run("somebody else needs approval", func(t *testing.T) {
		w := newWorld(t)
		ticket := done(w)
		w.write(ticket, dave, "/add-app chargeback go-app-template")
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 1, "has to approve")
	})
	t.Run("one at a time", func(t *testing.T) {
		w := newWorld(t)
		ticket := done(w)
		w.write(ticket, carol, "/add-person gina, Gina, viewer, gina-gh")
		w.write(ticket, carol, "/remove-app ledger")
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 1, "busy")
	})
	t.Run("rejected", func(t *testing.T) {
		w := newWorld(t)
		ticket := done(w)
		w.write(ticket, carol, "/add-app chargeback existing")
		w.step(ticket)
		w.write(ticket, approver, "/reject not yours")
		w.step(ticket)
		w.want(ticket, jira.StatusRejected, 1, "Rejected")
	})
	t.Run("many wrong commands get one answer", func(t *testing.T) {
		w := newWorld(t)
		ticket := done(w)
		before := len(ticket.comments)
		for range 5 {
			w.write(ticket, dave, "/do-something <script>alert(1)</script>")
		}
		w.write(ticket, dave, "no command")
		w.step(ticket)
		w.step(ticket)
		if answers := len(ticket.comments) - before - 6; answers != 1 {
			t.Errorf("%d answers", answers)
		}
		if strings.Contains(w.last(ticket), "script") {
			t.Errorf("the answer repeats the comment: %s", w.last(ticket))
		}
	})
}

func TestFailures(t *testing.T) {
	t.Run("the workflow fails and is tried again", func(t *testing.T) {
		w := newWorld(t)
		w.failStep = "Render the catalog"
		ticket := w.open(carol, typeAddApp, appForm("payments", "refunds"))
		w.step(ticket)
		w.step(ticket)
		w.want(ticket, jira.StatusFix, 1, "failed at: Render the catalog")
		w.failStep = ""
		w.write(ticket, carol, "/retry")
		w.step(ticket)
		w.want(ticket, jira.StatusProgress, 2, "On its way")
	})
	t.Run("the state is lost after the order", func(t *testing.T) {
		w := newWorld(t)
		w.ready = true
		ticket := w.open(carol, typeAddApp, appForm("payments", "refunds"))
		w.step(ticket)
		w.catalog[0].Apps = w.catalog[0].Apps[:1] // not deployed yet
		ticket.property = nil
		w.step(ticket)
		if len(w.orders) != 1 {
			t.Errorf("%d orders: the run of the first one was not found", len(w.orders))
		}
	})
	t.Run("a wrong field is named and not repeated", func(t *testing.T) {
		w := newWorld(t)
		ticket := w.open(dave, typeAddApp, appForm("payments", "${{ secrets.X }}"))
		w.step(ticket)
		w.want(ticket, jira.StatusFix, 0, "App: must be 3 to 40")
		if strings.Contains(w.last(ticket), "secrets.X") {
			t.Errorf("the value is repeated: %s", w.last(ticket))
		}
		ticket.form.App = "refunds"
		w.step(ticket)
		w.want(ticket, jira.StatusWaiting, 0, "+ app refunds")
	})
	t.Run("a new person has no access to the project", func(t *testing.T) {
		w := newWorld(t)
		w.ready, w.outsider = true, "712020:frank-0000"
		ticket := w.open(dave, typeNewTeam, teamForm())
		w.step(ticket)
		w.write(ticket, approver, "/approve")
		w.step(ticket)
		w.step(ticket)
		w.want(ticket, jira.StatusDone, 1, "Jira gives frank no ticket")
		said := len(ticket.comments)
		w.step(ticket)
		if len(ticket.comments) != said {
			t.Error("it is said again")
		}
	})
	t.Run("a team whose apps are still being deleted", func(t *testing.T) {
		w := newWorld(t)
		w.apps = true
		ticket := w.open(dave, "Platform: remove team", form{Team: "shop"})
		w.step(ticket)
		w.want(ticket, jira.StatusFix, 0, "still deleting")
	})
}

func TestSignIn(t *testing.T) {
	ask := func(w *world, author string) (*fakeIssue, *fakeIssue) {
		ticket := w.open(dave, typeAddApp, appForm("payments", "refunds"))
		w.step(ticket)
		w.write(ticket, author, "/reset-login")
		w.step(ticket)
		if len(w.issues) == 1 {
			return ticket, nil
		}
		return ticket, w.issues[1]
	}
	t.Run("for oneself, in a ticket of one's own", func(t *testing.T) {
		w := newWorld(t)
		ticket, login := ask(w, carol)
		if login == nil || login.assignee != carol {
			t.Fatal("no sign-in ticket for the person who asked")
		}
		if strings.Contains(w.last(ticket), secretLink) || !strings.Contains(w.last(login), secretLink) {
			t.Errorf("the link is in the wrong place: %s", w.last(ticket))
		}
		w.now = w.now.Add(linkLifetime + time.Second)
		w.step(login)
		w.want(login, jira.StatusDone, 0, "not used in time")
		w.write(login, carol, "/reset-login")
		w.step(login)
		w.want(login, jira.StatusProgress, 0, secretLink)
		w.write(ticket, carol, "/reset-login")
		w.step(ticket)
		if len(w.issues) != 2 {
			t.Errorf("%d tickets: the sign-in ticket was not used again", len(w.issues))
		}
	})
	t.Run("not for a stranger", func(t *testing.T) {
		w := newWorld(t)
		if ticket, login := ask(w, "712020:stranger-0"); login != nil || !strings.Contains(w.last(ticket), "belongs to nobody") {
			t.Errorf("said %s", w.last(ticket))
		}
	})
	t.Run("not in a ticket that others prepared", func(t *testing.T) {
		w := newWorld(t)
		trap := w.open(dave, jira.TypeLogin, form{})
		trap.assignee = carol
		ticket := w.open(dave, typeAddApp, appForm("payments", "refunds"))
		w.step(ticket)
		w.write(ticket, carol, "/reset-login")
		w.step(ticket)
		if len(trap.comments) != 0 || len(w.issues) != 3 {
			t.Errorf("%d comments on the trap, %d tickets", len(trap.comments), len(w.issues))
		}
	})
	t.Run("not when the ticket lost its level", func(t *testing.T) {
		w := newWorld(t)
		_, login := ask(w, carol)
		login.level = ""
		login.comments = nil
		w.write(login, carol, "/reset-login")
		w.step(login)
		if strings.Contains(w.last(login), secretLink) {
			t.Error("a link in a ticket that everybody sees")
		}
	})
}
