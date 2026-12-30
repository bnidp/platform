package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bnidp/platform/extensions/jira/jira"
	"github.com/bnidp/platform/extensions/jira/request"
)

const (
	// A run shows up in GitHub's list a moment after it was ordered. After this time it is ordered again, under the
	// same name.
	orderAgain = 3 * time.Minute
	slowAfter  = 30 * time.Minute

	// outdated finds these two again on the ticket.
	planTitle    = "The platform team has to approve this:"
	approvedText = "Approved. The change is on its way."
)

// engine takes one ticket one step further, as often as it is called. Every step may be repeated: what it did is
// looked up in Jira, GitHub, Kanidm and the cluster before it is done again.
type engine struct {
	tickets *tickets
	github  github
	kanidm  kanidm
	cluster cluster
	key     ed25519.PrivateKey
	config  config
	metrics *metrics
	now     func() time.Time
}

// visit is one ticket while it is handled.
type visit struct {
	engine
	ticket  *ticket
	state   state
	catalog []request.Team
}

func (v *visit) save(ctx context.Context) error {
	s, err := sealState(v.ticket.ID, v.state, v.key)
	if err != nil {
		return err
	}
	return v.tickets.saveState(ctx, v.ticket.Key, s)
}

func (v *visit) say(ctx context.Context, cause int64, blocks ...jira.Node) error {
	_, err := v.tickets.say(ctx, v.ticket, cause, blocks...)
	return err
}

func (v *visit) public() ed25519.PublicKey { return v.key.Public().(ed25519.PublicKey) }

// handle returns whether the ticket waits for something other than a person, and when it was updated last.
func (e engine) handle(ctx context.Context, key string, catalog []request.Team) (waits bool, updated string, err error) {
	on, err := e.tickets.read(ctx, key)
	if err != nil {
		return false, "", err
	}
	v := &visit{engine: e, ticket: on, catalog: catalog}
	if on.Sealed != nil {
		if v.state, err = openState(on.ID, *on.Sealed, v.public()); err != nil {
			return false, on.Updated, v.closeForged(ctx)
		}
	}
	if v.state.Phase == phaseClosed {
		return false, on.Updated, nil
	}
	if err := e.tickets.readComments(ctx, on, v.state.oldestNeeded()); err != nil {
		return false, "", err
	}
	// Without a state the ticket is new, or somebody removed it: commands from before are never carried out again.
	if on.Sealed == nil && len(on.comments) > 0 {
		v.state.Seen = on.comments[len(on.comments)-1].number
	}
	if on.Type == jira.TypeLogin {
		err = v.signInTicket(ctx)
	} else if _, known := jira.Types[on.Type]; known {
		err = v.requestTicket(ctx)
	}
	waits = len(v.state.Greet) > 0 || slices.Contains([]phase{phaseRunning, phaseApplying, phaseLink}, v.state.Phase)
	return waits, on.Updated, err
}

// oldestNeeded: comments up to this one are done with. Those since the cause of the pending request are read again,
// to find what the service said already.
func (s state) oldestNeeded() int64 {
	if s.Pending != nil && s.Pending.Cause < s.Seen {
		return s.Pending.Cause
	}
	return s.Seen
}

// closeForged: whoever wrote the state could also have taken an approval back in time.
func (v *visit) closeForged(ctx context.Context) error {
	v.metrics.failed("state")
	v.state = state{Phase: phaseClosed}
	if err := v.say(ctx, 0, jira.Paragraph(jira.Text("Somebody other than the platform changed what it keeps on this ticket. Nothing works here any more: please open a new one."))); err != nil {
		return err
	}
	if err := v.save(ctx); err != nil {
		return err
	}
	return v.tickets.move(ctx, v.ticket, jira.StatusRejected)
}

func (v *visit) requestTicket(ctx context.Context) error {
	if err := v.readForm(ctx); err != nil {
		return err
	}
	if err := v.readCommands(ctx, v.requestCommand); err != nil {
		return err
	}
	if err := v.progress(ctx); err != nil {
		return err
	}
	return v.greet(ctx)
}

// readForm looks at the fields until their request is on its way. Afterwards a change of them starts nothing.
func (v *visit) readForm(ctx context.Context) error {
	open := slices.Contains([]phase{phaseNew, phaseFix, phaseWaiting}, v.state.Phase)
	if !open || (v.state.Pending != nil && !v.state.Pending.FromForm) {
		return nil
	}
	content, err := json.Marshal(v.ticket.Form)
	if err != nil {
		return fmt.Errorf("encode the form of %s: %w", v.ticket.Key, err)
	}
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:8])
	if digest == v.state.Form {
		return nil
	}
	v.state.Form = digest
	cause := v.state.Seen
	if !v.ticket.Creator.person() {
		return v.refuseForm(ctx, cause, request.Problem{Field: "Creator", Rule: "a request must come from a person"})
	}
	r, err := v.ticket.Form.request()
	if err == nil {
		err = v.check(ctx, r)
	}
	var problem request.Problem
	if errors.As(err, &problem) {
		return v.refuseForm(ctx, cause, problem)
	}
	if err != nil {
		return err
	}
	return v.accept(ctx, pending{Request: r, Requester: v.ticket.Creator.AccountID, FromForm: true, Cause: cause})
}

// check adds to the rules of the catalog what only the cluster knows.
func (v *visit) check(ctx context.Context, r request.Request) error {
	if err := request.Check(r, v.catalog); err != nil {
		return err
	}
	if r.Action != request.RemoveTeam {
		return nil
	}
	busy, err := v.cluster.hasApplications(ctx, r.Team)
	if err != nil {
		return err
	}
	if busy {
		return request.Problem{Field: "Team", Rule: "Argo CD is still deleting its last apps: try again in some minutes"}
	}
	return nil
}

func (v *visit) refuseForm(ctx context.Context, cause int64, problem request.Problem) error {
	v.state.Phase, v.state.Pending = phaseFix, nil
	v.metrics.outcome(string(jira.Types[v.ticket.Type]), "invalid")
	if err := v.say(ctx, cause, jira.Paragraph(jira.Text("This cannot be done yet. "+problem.Error()+".")),
		jira.Paragraph(jira.Text("Please correct the field: the ticket is read again by itself."))); err != nil {
		return err
	}
	if err := v.tickets.move(ctx, v.ticket, jira.StatusFix); err != nil {
		return err
	}
	return v.save(ctx)
}

// accept shows a checked request, and orders it when nobody has to approve it.
func (v *visit) accept(ctx context.Context, p pending) error {
	v.state.Team = p.Request.Team
	if !request.NeedsApproval(p.Request, v.catalog, p.Requester) {
		p.Approval = request.ByTeamMember
		if err := v.say(ctx, p.Cause, jira.Paragraph(jira.Text("On its way. This changes only apps of your own team, so nobody has to approve it.")), jira.Code(planLines(p.Request))); err != nil {
			return err
		}
		return v.start(ctx, p)
	}
	blocks := []jira.Node{jira.Paragraph(jira.Text(planTitle)), jira.Code(planLines(p.Request))}
	for _, member := range accounts(p.Request) {
		blocks = append(blocks, jira.Paragraph(jira.Mention(member.JiraAccount), jira.Text(" signs in as "+member.Name+" and gets the link for it.")))
	}
	blocks = append(blocks, jira.Paragraph(jira.Text(approverHint(p.Request))),
		jira.Paragraph(jira.Text(verbApprove+" or "+verbReject+" <reason>, as a comment of its own.")))
	number, err := v.tickets.say(ctx, v.ticket, p.Cause, blocks...)
	if err != nil {
		return err
	}
	p.Plan = number
	v.state.Phase, v.state.Pending = phaseWaiting, &p
	if err := v.tickets.move(ctx, v.ticket, jira.StatusWaiting); err != nil {
		return err
	}
	v.metrics.outcome(string(p.Request.Action), "planned")
	return v.save(ctx)
}

// approverHint says what no program can check.
func approverHint(r request.Request) string {
	switch {
	case len(r.Members) > 0:
		return "Before approving: are the people who they say, and are the GitHub logins theirs? The login of an admin gets write access."
	case r.Role == request.Admin:
		return "Before approving: is this person known to the team? An admin changes everything the team has, prod included, and a GitHub login in the catalog gets write access."
	case r.App != nil && r.App.Template == "":
		return "Before approving: the team gets write access to a repository that exists, and with a folder also to those of other teams in it."
	case r.Action == request.RemoveTeam:
		return "Before approving: the namespaces and every database of the team are deleted. Backups and what is on GitHub stay."
	default:
		return "Before approving: is this wanted by the team?"
	}
}

func (v *visit) start(ctx context.Context, p pending) error {
	v.state.Orders++
	id, err := request.Digest(v.ticket.Key, p.Request, v.state.Orders)
	if err != nil {
		return err
	}
	p.ID, p.Started = id, v.now()
	v.state.Phase, v.state.Pending = phaseRunning, &p
	if err := v.tickets.move(ctx, v.ticket, jira.StatusProgress); err != nil {
		return err
	}
	v.metrics.outcome(string(p.Request.Action), "started")
	return v.save(ctx)
}

// readCommands handles every new comment once. A wrong command is answered with the help, once per visit: a flood
// of them does not become a flood of answers.
func (v *visit) readCommands(ctx context.Context, handle func(context.Context, comment, command) error) error {
	helped := false
	for _, c := range slices.Clone(v.ticket.comments) {
		if c.number <= v.state.Seen {
			continue
		}
		v.state.Seen = c.number
		parsed, err := parseCommand(c.Body, v.state.Team)
		switch {
		case errors.Is(err, errNotACommand) || !c.Author.person():
			continue
		// Apps and administrators may be able to edit what others wrote.
		case c.UpdateAuthor.AccountID != c.Author.AccountID:
			err = v.say(ctx, c.number, jira.Paragraph(jira.Text("Somebody else edited this command, so it does not count. Please write it again.")))
		case err != nil || parsed.verb == verbHelp:
			if !helped {
				err = v.help(ctx, c.number, err)
			} else {
				err = nil
			}
			helped = true
		default:
			err = handle(ctx, c, parsed)
		}
		if err != nil {
			return err
		}
		if err := v.save(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (v *visit) help(ctx context.Context, cause int64, wrong error) error {
	first := "What can be asked for here, one command per comment:"
	if wrong != nil {
		first = "This was not understood: " + wrong.Error() + ". " + first
	}
	lines := `/add-app <name> <template, for example go-app-template>
/add-app <name> existing
/add-app <name> <repository>/<folder>
/remove-app <name>
/add-person <name>, <Display Name>, <admin or viewer>, <GitHub login or ->, @mention
/set-role <name> <admin or viewer>
/remove-person <name>
/remove-team
/reset-login: a new link for your own sign-in, which only you can see
/retry: once more what failed
/approve, /reject <reason>: for the platform team`
	return v.say(ctx, cause, jira.Paragraph(jira.Text(first)), jira.Code(lines))
}

func (v *visit) answer(ctx context.Context, c comment, text string) error {
	return v.say(ctx, c.number, jira.Paragraph(jira.Text(text)))
}

func (v *visit) requestCommand(ctx context.Context, c comment, given command) error {
	switch given.verb {
	case verbApprove, verbReject:
		return v.decide(ctx, c, given.verb == verbApprove)
	case verbResetLogin:
		return v.resetLogin(ctx, c)
	case verbRetry:
		if v.state.Phase != phaseFailed {
			return v.answer(ctx, c, "Nothing has failed here.")
		}
		again := *v.state.Pending
		again.Cause, again.Requester, again.Plan = c.number, c.Author.AccountID, 0
		again.PullRequest, again.SlowTold, again.Ordered = "", false, time.Time{}
		return v.plan(ctx, c, again)
	}
	if v.state.Team == "" {
		return v.answer(ctx, c, "The form of this ticket has to be right first.")
	}
	if slices.Contains([]phase{phaseWaiting, phaseRunning, phaseApplying}, v.state.Phase) {
		return v.answer(ctx, c, "This ticket is busy with another request. Please ask again when that is done, or open another ticket.")
	}
	return v.plan(ctx, c, pending{Request: *given.change, Requester: c.Author.AccountID, Cause: c.number})
}

// plan is what readForm does for a form: check, then accept. The ticket keeps its status when the command is wrong.
func (v *visit) plan(ctx context.Context, c comment, p pending) error {
	err := v.check(ctx, p.Request)
	var problem request.Problem
	if errors.As(err, &problem) {
		v.metrics.outcome(string(p.Request.Action), "invalid")
		return v.answer(ctx, c, "This cannot be done. "+problem.Error()+".")
	}
	if err != nil {
		return err
	}
	return v.accept(ctx, p)
}

// decide is an approval or a rejection. It counts when it comes from a person of the platform team, after the
// request was shown, and for a request of somebody else.
func (v *visit) decide(ctx context.Context, c comment, approved bool) error {
	p := v.state.Pending
	if v.state.Phase != phaseWaiting || p == nil {
		return v.answer(ctx, c, "Nothing waits for an approval here.")
	}
	allowed, err := v.tickets.approves(ctx, c.Author.AccountID)
	if err != nil {
		return err
	}
	if !allowed {
		return v.answer(ctx, c, "Only the platform team can do this.")
	}
	if c.number <= p.Plan {
		return v.answer(ctx, c, "The request has changed since. Please look at it again, and then approve or reject it once more.")
	}
	if v.outdated(*p) {
		return v.accept(ctx, *p)
	}
	if !approved {
		v.state.Phase, v.state.Pending = phaseRejected, nil
		v.metrics.outcome(string(p.Request.Action), "rejected")
		if err := v.answer(ctx, c, "Rejected by the platform team; the reason is above."); err != nil {
			return err
		}
		return v.tickets.move(ctx, v.ticket, jira.StatusRejected)
	}
	if p.Requester == c.Author.AccountID && !v.config.selfApproval {
		return v.answer(ctx, c, "Nobody approves their own request: somebody else of the platform team has to.")
	}
	// The catalog may have changed while the ticket waited.
	err = v.check(ctx, p.Request)
	var problem request.Problem
	if errors.As(err, &problem) {
		v.state.Phase = phaseFailed
		if err := v.answer(ctx, c, "This is no longer possible. "+problem.Error()+"."); err != nil {
			return err
		}
		return v.tickets.move(ctx, v.ticket, jira.StatusFix)
	}
	if err != nil {
		return err
	}
	p.Approval = request.ByPlatformTeam
	if err := v.answer(ctx, c, approvedText); err != nil {
		return err
	}
	return v.start(ctx, *p)
}

// outdated tells whether the ticket went on after this request was shown: another one was shown, or this one was
// approved and more was said since. The signature of a state does not say that it is the last one, and whoever may
// edit the ticket can put an old one back. What the service said, they can neither change nor delete.
func (v *visit) outdated(p pending) bool {
	approved := false
	for _, c := range v.ticket.comments {
		if c.Author.AccountID != v.tickets.self || c.number <= p.Plan {
			continue
		}
		lines, err := jira.Lines(c.Body)
		if approved || err != nil || slices.Contains(lines, planTitle) {
			return true
		}
		approved = slices.Contains(lines, approvedText)
	}
	return false
}

// progress follows the order through GitHub and the cluster.
func (v *visit) progress(ctx context.Context) error {
	if v.state.Phase == phaseRunning {
		if err := v.followRun(ctx); err != nil {
			return err
		}
	}
	if v.state.Phase == phaseApplying {
		return v.followCluster(ctx)
	}
	return nil
}

func (v *visit) followRun(ctx context.Context) error {
	p := v.state.Pending
	found, exists, err := v.github.find(ctx, v.ticket.Key, p.ID, p.Started)
	if err != nil {
		return err
	}
	if !exists {
		if v.now().Sub(p.Ordered) < orderAgain {
			return nil
		}
		return v.order(ctx)
	}
	if p.PullRequest == "" {
		if p.PullRequest, err = v.github.pullRequest(ctx, v.ticket.Key, p.ID); err != nil {
			return err
		}
		if p.PullRequest != "" {
			if err := v.say(ctx, p.Cause, jira.Paragraph(jira.Text("The change is "), jira.Link("a pull request", p.PullRequest), jira.Text(". It is merged when its checks pass, which takes some minutes."))); err != nil {
				return err
			}
			if err := v.save(ctx); err != nil {
				return err
			}
		}
	}
	if found.Status != "completed" {
		return nil
	}
	if found.Conclusion == "success" {
		v.state.Phase = phaseApplying
		return v.save(ctx)
	}
	step, err := v.github.failedStep(ctx, found.ID)
	if err != nil {
		return err
	}
	if step == stepRelease {
		v.state.Phase = phaseApplying
		if err := v.say(ctx, p.Cause, jira.Paragraph(jira.Text("The change is merged, but the platform was not released with it. The platform team has to start the workflow Release: "), jira.Link("log", found.URL))); err != nil {
			return err
		}
		return v.save(ctx)
	}
	if step == "" {
		step = "the start of the run"
	}
	v.state.Phase = phaseFailed
	v.metrics.outcome(string(p.Request.Action), "failed")
	if err := v.say(ctx, p.Cause, jira.Paragraph(jira.Text("The change failed at: "+step+". Nothing was merged. "), jira.Link("Log", found.URL)),
		jira.Paragraph(jira.Text(verbRetry+" tries it once more. If that does not help, the platform team has to look at the log."))); err != nil {
		return err
	}
	if err := v.tickets.move(ctx, v.ticket, jira.StatusFix); err != nil {
		return err
	}
	return v.save(ctx)
}

func (v *visit) order(ctx context.Context) error {
	p := v.state.Pending
	order := request.Order{Issue: v.ticket.Key, ID: p.ID, Issued: v.now().UTC().Truncate(time.Second), Approval: p.Approval, Request: p.Request}
	encoded, signature, err := request.Sign(order, v.key)
	if err != nil {
		return err
	}
	p.Ordered = v.now()
	if err := v.save(ctx); err != nil {
		return err
	}
	return v.github.order(ctx, order, encoded, signature)
}

func (v *visit) followCluster(ctx context.Context) error {
	p := v.state.Pending
	if request.Applied(p.Request, v.catalog) {
		done, err := v.cluster.done(ctx, p.Request)
		if err != nil {
			return err
		}
		if done {
			return v.finish(ctx)
		}
	}
	if p.SlowTold || v.now().Sub(p.Started) < slowAfter {
		return nil
	}
	p.SlowTold = true
	if err := v.say(ctx, p.Cause, jira.Paragraph(jira.Text("The change is merged, but not everything is there after 30 minutes. The platform team sees the reason with: mise run lab:status"))); err != nil {
		return err
	}
	return v.save(ctx)
}

func (v *visit) finish(ctx context.Context) error {
	p := v.state.Pending
	if err := v.say(ctx, p.Cause, v.doneText(p.Request)...); err != nil {
		return err
	}
	if err := v.tickets.move(ctx, v.ticket, jira.StatusDone); err != nil {
		return err
	}
	v.metrics.outcome(string(p.Request.Action), "done")
	v.state.Phase, v.state.Greet, v.state.Pending = phaseDone, accounts(p.Request), nil
	return v.save(ctx)
}

func (v *visit) doneText(r request.Request) []jira.Node {
	platform := v.config.baseDomain
	blocks := []jira.Node{jira.Paragraph(jira.Text("Done:")), jira.Code(planLines(r))}
	if r.App != nil {
		repository := r.App.Name
		if r.App.Repository != "" {
			repository = r.App.Repository
		}
		owner, _, _ := strings.Cut(v.config.repository, "/")
		staging, prod := "https://"+r.App.Name+"-staging."+platform, "https://"+r.App.Name+"."+platform
		blocks = append(blocks, jira.Paragraph(jira.Link("Repository", "https://github.com/"+owner+"/"+repository),
			jira.Text(". After the first release: "), jira.Link("staging", staging), jira.Text(" and "), jira.Link("prod", prod), jira.Text(".")))
	}
	if r.Action != request.RemoveTeam && r.Action != request.RemovePerson {
		blocks = append(blocks, jira.Paragraph(jira.Link("Promotions", "https://kargo."+platform+"/project/"+r.Team), jira.Text(", "),
			jira.Link("deployments", "https://argocd."+platform), jira.Text(", "),
			jira.Link("what happens next", "https://github.com/"+v.config.repository+"/blob/main/docs/onboarding.md")))
	}
	if r.Action == request.SetRole {
		blocks = append(blocks, jira.Paragraph(jira.Text("It counts from the next sign-in: to have it at once, sign out and in again.")))
	}
	if slices.ContainsFunc(r.Members, func(m request.Member) bool { return m.JiraAccount == "" }) {
		blocks = append(blocks, jira.Paragraph(jira.Text("Who has no Jira account gets the first password from the platform team, in private.")))
	}
	if len(accounts(r)) > 0 {
		blocks = append(blocks, jira.Paragraph(jira.Text("Every new person gets a ticket with the link for the first sign-in, which nobody else can see.")))
	}
	return blocks
}
