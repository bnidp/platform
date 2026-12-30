package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/bnidp/platform/extensions/jira/jira"
	"github.com/bnidp/platform/extensions/jira/request"
)

// greet gives every new person a sign-in ticket. Jira refuses one for an account that may not use the project: the
// ticket says so, because trying again would not help.
func (v *visit) greet(ctx context.Context) error {
	for len(v.state.Greet) > 0 {
		member := v.state.Greet[0]
		_, err := v.link(ctx, member)
		if jira.IsStatus(err, http.StatusBadRequest) {
			err = v.say(ctx, 0, jira.Paragraph(jira.Text("Jira gives "+member.Name+" no ticket, so there is no link for the sign-in: has this account access to this project? "+
				"With access, this person writes "+verbResetLogin+" here. Without it, the platform team hands over a first password in private.")))
		}
		if err != nil {
			return err
		}
		v.state.Greet = v.state.Greet[1:]
		if err := v.save(ctx); err != nil {
			return err
		}
	}
	return nil
}

// resetLogin makes a link for whoever asks, and for nobody else.
func (v *visit) resetLogin(ctx context.Context, c comment) error {
	member, _, found := request.FindPerson(v.catalog, c.Author.AccountID)
	if !found {
		return v.answer(ctx, c, "Your Jira account belongs to nobody in the catalog. The platform team can help.")
	}
	key, err := v.link(ctx, member)
	if err != nil {
		return err
	}
	v.metrics.outcome("reset-login", "done")
	return v.answer(ctx, c, "A new link is in "+key+", which only you can see.")
}

// link puts a new link into the sign-in ticket of a person and returns the key of that ticket.
func (v *visit) link(ctx context.Context, member request.Member) (string, error) {
	known, err := v.tickets.signInTickets(ctx, member.JiraAccount)
	if err != nil {
		return "", err
	}
	for _, candidate := range known {
		on, err := v.signInVisit(ctx, candidate.Key)
		if err != nil {
			return "", err
		}
		if on.private(member.JiraAccount) && on.state.SignIn != nil && on.state.SignIn.Person == member.Name {
			return candidate.Key, on.newLink(ctx, member)
		}
	}
	key, err := v.tickets.createSignIn(ctx, member.Name, member.JiraAccount)
	if err != nil {
		return "", err
	}
	on, err := v.signInVisit(ctx, key)
	if err != nil {
		return "", err
	}
	return key, on.newLink(ctx, member)
}

func (v *visit) signInVisit(ctx context.Context, key string) (*visit, error) {
	on, err := v.tickets.read(ctx, key)
	if err != nil {
		return nil, err
	}
	result := &visit{engine: v.engine, ticket: on, catalog: v.catalog}
	if on.Sealed == nil {
		return result, nil
	}
	if result.state, err = openState(on.ID, *on.Sealed, v.public()); err != nil {
		// Not used again: `private` holds, but its state does not name a person.
		result.state = state{Phase: phaseClosed}
	}
	return result, nil
}

// private tells whether a ticket is one that the service made for this account and that nobody else sees.
func (v *visit) private(account string) bool {
	return v.ticket.Type == jira.TypeLogin && v.ticket.Level == jira.LevelPerson && account != "" &&
		v.ticket.Creator.AccountID == v.tickets.self && v.ticket.Assignee.AccountID == account
}

// newLink notes the comment before the link is in it: if the pod stops in between, the comment is still taken care
// of. The mail about the new comment has no link, because that is edited in.
func (v *visit) newLink(ctx context.Context, member request.Member) error {
	if !v.private(member.JiraAccount) {
		return fmt.Errorf("%s is not private to its person: no link is written there", v.ticket.Key)
	}
	before, err := v.kanidm.credentials(ctx, member.Name)
	if err != nil {
		return err
	}
	expires := v.now().Add(linkLifetime)
	link, err := v.kanidm.link(ctx, member.Name)
	if err != nil {
		return err
	}
	if v.state.SignIn != nil && v.state.Phase == phaseLink {
		if err := v.tickets.rewrite(ctx, v.ticket.Key, v.state.SignIn.Comment, jira.Paragraph(jira.Text("There is a newer link below."))); err != nil {
			return err
		}
	}
	number, err := v.tickets.say(ctx, &ticket{Key: v.ticket.Key}, 0, jira.Paragraph(jira.Mention(member.JiraAccount),
		jira.Text(" there is a link for your sign-in to the platform as "+member.Name+". Open this ticket to see it.")))
	if err != nil {
		return err
	}
	id := strconv.FormatInt(number, 10)
	v.state.Phase = phaseLink
	v.state.SignIn = &signIn{Person: member.Name, Comment: id, Expires: expires, Before: before}
	if err := v.save(ctx); err != nil {
		return err
	}
	if err := v.tickets.rewrite(ctx, v.ticket.Key, id,
		jira.Paragraph(jira.Mention(member.JiraAccount), jira.Text(" this link sets up your sign-in to the platform as "+member.Name+": "), jira.Link(v.kanidm.signInURL, link)),
		jira.Paragraph(jira.Text("Choose Add Passkey, or set a password and then Add TOTP, which is a code from an authenticator app. A password alone cannot be saved. Then choose Save Changes.")),
		jira.Paragraph(jira.Text("It works once, and until "+expires.UTC().Format("15:04 on 2 January 2006")+" UTC. Give it to nobody: whoever opens it becomes you. "+
			"If it is too late, write "+verbResetLogin+" here."))); err != nil {
		return err
	}
	return v.tickets.move(ctx, v.ticket, jira.StatusProgress)
}

// signInTicket takes a link away when it was used or its time is over, and makes a new one when its person asks.
func (v *visit) signInTicket(ctx context.Context) error {
	if v.state.SignIn == nil || !v.private(v.ticket.Assignee.AccountID) {
		return nil // made by hand
	}
	if v.state.Phase == phaseLink {
		if err := v.endLink(ctx); err != nil {
			return err
		}
	}
	return v.readCommands(ctx, func(ctx context.Context, c comment, given command) error {
		if given.verb != verbResetLogin {
			return v.answer(ctx, c, "This ticket knows only "+verbResetLogin+". Everything else belongs in a ticket for a request.")
		}
		member, _, found := request.FindPerson(v.catalog, c.Author.AccountID)
		if !found || c.Author.AccountID != v.ticket.Assignee.AccountID || member.Name != v.state.SignIn.Person {
			return v.answer(ctx, c, "Only the person this ticket is for can do this, and only while they are in the catalog.")
		}
		v.metrics.outcome("reset-login", "done")
		return v.newLink(ctx, member)
	})
}

func (v *visit) endLink(ctx context.Context) error {
	s := v.state.SignIn
	text := ""
	now, err := v.kanidm.credentials(ctx, s.Person)
	switch {
	case notFound(err):
		text = "This person is no longer on the platform."
	case err != nil:
		return err
	case now != s.Before:
		text = "The link was used, and is gone. If that was not you, tell the platform team at once."
	case v.now().After(s.Expires):
		text = "The link was not used in time, and is gone. Write " + verbResetLogin + " here for a new one."
	default:
		return nil
	}
	if err := v.tickets.rewrite(ctx, v.ticket.Key, s.Comment, jira.Paragraph(jira.Text(text))); err != nil {
		return err
	}
	if err := v.tickets.move(ctx, v.ticket, jira.StatusDone); err != nil {
		return err
	}
	v.state.Phase = phaseDone
	return v.save(ctx)
}
