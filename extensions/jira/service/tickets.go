package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bnidp/platform/extensions/jira/jira"
)

// user is an account as Jira shows it.
type user struct {
	AccountID   string `json:"accountId"`
	AccountType string `json:"accountType"`
}

// person tells whether a human is behind the account. Apps are members of groups of administrators too.
func (u user) person() bool { return u.AccountType == "atlassian" }

// comment is one comment, by the number that Jira counts up.
type comment struct {
	ID           string    `json:"id"`
	Author       user      `json:"author"`
	UpdateAuthor user      `json:"updateAuthor"`
	Body         jira.Node `json:"body"`
	number       int64
}

type ticket struct {
	ID       string
	Key      string
	Type     string
	Status   string
	Updated  string
	Creator  user
	Assignee user
	Level    string
	Form     form
	Sealed   *sealed
	comments []comment // the oldest first
}

// tickets is Jira as the service uses it. Numbers of fields and groups are looked up at the start.
type tickets struct {
	client  *jira.Client
	project string
	fields  map[string]string
	groupID string
	self    string // account of the service
}

func openTickets(ctx context.Context, client *jira.Client, settings jira.Settings) (*tickets, error) {
	t := &tickets{client: client, project: settings.Project, fields: map[string]string{}}
	var self user
	if err := client.Call(ctx, "GET", "/rest/api/3/myself", nil, &self); err != nil {
		return nil, err
	}
	t.self = self.AccountID

	var known []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := client.Call(ctx, "GET", "/rest/api/3/field", nil, &known); err != nil {
		return nil, err
	}
	for _, name := range []string{jira.FieldTeam, jira.FieldDescription, jira.FieldMembers, jira.FieldApp, jira.FieldRepository, jira.FieldFolder} {
		for _, field := range known {
			if field.Name != name {
				continue
			}
			if t.fields[name] != "" {
				return nil, fmt.Errorf("the site has more than one field %q", name)
			}
			t.fields[name] = field.ID
		}
		if t.fields[name] == "" {
			return nil, fmt.Errorf("the site has no field %q: run mise run jira:setup", name)
		}
	}

	var groups struct {
		Values []struct {
			ID string `json:"groupId"`
		} `json:"values"`
	}
	if err := client.Call(ctx, "GET", "/rest/api/3/group/bulk?groupName="+url.QueryEscape(settings.ApproverGroup), nil, &groups); err != nil {
		return nil, err
	}
	if len(groups.Values) != 1 {
		return nil, fmt.Errorf("the site has %d groups %q, want one", len(groups.Values), settings.ApproverGroup)
	}
	t.groupID = groups.Values[0].ID
	return t, nil
}

// approves tells whether an account is in the group of those who approve, now. Asked this way round, the token of
// the service needs no scope for the configuration of Jira.
func (t *tickets) approves(ctx context.Context, account string) (bool, error) {
	var groups []struct {
		ID string `json:"groupId"`
	}
	if err := t.client.Call(ctx, "GET", "/rest/api/3/user/groups?accountId="+url.QueryEscape(account), nil, &groups); err != nil {
		return false, err
	}
	for _, group := range groups {
		if group.ID == t.groupID {
			return true, nil
		}
	}
	return false, nil
}

// changed is a ticket in the answer to a search.
type changed struct {
	Key     string
	Updated string
}

// search returns the tickets that changed within a time, and those that wait for something other than a person.
func (t *tickets) search(ctx context.Context, within time.Duration) ([]changed, error) {
	return t.query(ctx, fmt.Sprintf(`project = "%s" AND (updated >= "-%dm" OR status = "%s") ORDER BY updated ASC`,
		t.project, int(within.Minutes()), jira.StatusProgress))
}

func (t *tickets) query(ctx context.Context, jql string) ([]changed, error) {
	var found []changed
	next := ""
	for {
		var page struct {
			Issues []struct {
				Key    string `json:"key"`
				Fields struct {
					Updated string `json:"updated"`
				} `json:"fields"`
			} `json:"issues"`
			NextPageToken string `json:"nextPageToken"`
		}
		path := "/rest/api/3/search/jql?fields=updated&maxResults=100&jql=" + url.QueryEscape(jql)
		if next != "" {
			path += "&nextPageToken=" + url.QueryEscape(next)
		}
		if err := t.client.Call(ctx, "GET", path, nil, &page); err != nil {
			return nil, err
		}
		for _, issue := range page.Issues {
			found = append(found, changed{Key: issue.Key, Updated: issue.Fields.Updated})
		}
		if next = page.NextPageToken; next == "" {
			return found, nil
		}
	}
}

func issuePath(key string) string { return "/rest/api/3/issue/" + url.PathEscape(key) }

func (t *tickets) read(ctx context.Context, key string) (*ticket, error) {
	var issue struct {
		ID         string                     `json:"id"`
		Key        string                     `json:"key"`
		Fields     map[string]json.RawMessage `json:"fields"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	names := []string{"status", "issuetype", "creator", "assignee", "security", "updated"}
	for _, id := range t.fields {
		names = append(names, id)
	}
	slices.Sort(names)
	path := issuePath(key) + "?properties=" + propertyKey + "&fields=" + strings.Join(names, ",")
	if err := t.client.Call(ctx, "GET", path, nil, &issue); err != nil {
		return nil, err
	}
	result := &ticket{ID: issue.ID, Key: issue.Key}
	var errs []error
	decode := func(name string, into any) {
		if raw := issue.Fields[name]; len(raw) > 0 {
			if err := json.Unmarshal(raw, into); err != nil {
				errs = append(errs, fmt.Errorf("field %s of %s: %w", name, key, err))
			}
		}
	}
	type named struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	var status, issueType, level, repository named
	decode("status", &status)
	decode("issuetype", &issueType)
	decode("security", &level)
	decode("creator", &result.Creator)
	decode("assignee", &result.Assignee)
	decode("updated", &result.Updated)
	decode(t.fields[jira.FieldTeam], &result.Form.Team)
	decode(t.fields[jira.FieldDescription], &result.Form.Description)
	decode(t.fields[jira.FieldMembers], &result.Form.Members)
	decode(t.fields[jira.FieldApp], &result.Form.App)
	decode(t.fields[jira.FieldRepository], &repository)
	decode(t.fields[jira.FieldFolder], &result.Form.Folder)
	if raw := issue.Properties[propertyKey]; len(raw) > 0 {
		result.Sealed = &sealed{}
		if err := json.Unmarshal(raw, result.Sealed); err != nil {
			// Not written by the service: openState refuses it.
			result.Sealed = &sealed{}
		}
	}
	result.Status, result.Type, result.Level = status.Name, issueType.Name, level.Name
	result.Form.Type, result.Form.Repository = issueType.Name, repository.Value
	return result, errors.Join(errs...)
}

// readComments fills in the comments after a number, the oldest first.
func (t *tickets) readComments(ctx context.Context, into *ticket, after int64) error {
	var all []comment
	for start := 0; ; {
		var page struct {
			Comments []comment `json:"comments"`
			Total    int       `json:"total"`
		}
		path := issuePath(into.Key) + "/comment?orderBy=-created&maxResults=100&startAt=" + strconv.Itoa(start)
		if err := t.client.Call(ctx, "GET", path, nil, &page); err != nil {
			return err
		}
		older := false
		for _, c := range page.Comments {
			number, err := strconv.ParseInt(c.ID, 10, 64)
			if err != nil {
				return fmt.Errorf("a comment of %s has the number %q: %w", into.Key, c.ID, err)
			}
			if c.number = number; number <= after {
				older = true
				continue
			}
			all = append(all, c)
		}
		if start += len(page.Comments); older || len(page.Comments) == 0 || start >= page.Total {
			break
		}
	}
	slices.SortFunc(all, func(a, b comment) int { return int(a.number - b.number) })
	into.comments = all
	return nil
}

// say posts a comment and returns its number. When the pod stopped after posting and before it noted that, the
// same text is already there, after what caused it: then nothing is posted again. Only the last thing the service
// said counts: a request that was changed and changed back is shown again, so that an approval means what stands last.
func (t *tickets) say(ctx context.Context, on *ticket, cause int64, blocks ...jira.Node) (int64, error) {
	body := jira.Document(blocks...)
	wanted, err := jira.Lines(body)
	if err != nil {
		return 0, fmt.Errorf("the service wrote something that is no text: %w", err)
	}
	for _, c := range slices.Backward(on.comments) {
		if c.Author.AccountID != t.self {
			continue
		}
		if there, err := jira.Lines(c.Body); err == nil && c.number > cause && slices.Equal(there, wanted) {
			return c.number, nil
		}
		break
	}
	var created comment
	if err := t.client.Call(ctx, "POST", issuePath(on.Key)+"/comment", map[string]any{"body": body}, &created); err != nil {
		return 0, err
	}
	if created.number, err = strconv.ParseInt(created.ID, 10, 64); err != nil {
		return 0, fmt.Errorf("a new comment of %s has the number %q: %w", on.Key, created.ID, err)
	}
	created.Author.AccountID = t.self
	on.comments = append(on.comments, created)
	return created.number, nil
}

// rewrite changes a comment of the service. It is never deleted: Jira keeps the text of a deleted comment in the
// history of the ticket, and that of an edited one nowhere. The project sends no mail for an edited comment.
func (t *tickets) rewrite(ctx context.Context, key, commentID string, blocks ...jira.Node) error {
	return t.client.Call(ctx, "PUT", issuePath(key)+"/comment/"+url.PathEscape(commentID)+"?notifyUsers=false",
		map[string]any{"body": jira.Document(blocks...)}, nil)
}

func (t *tickets) saveState(ctx context.Context, key string, s sealed) error {
	return t.client.Call(ctx, "PUT", issuePath(key)+"/properties/"+propertyKey, s, nil)
}

// move brings a ticket to a status.
func (t *tickets) move(ctx context.Context, on *ticket, status string) error {
	if on.Status == status {
		return nil
	}
	var possible struct {
		Transitions []struct {
			ID string `json:"id"`
			To struct {
				Name string `json:"name"`
			} `json:"to"`
		} `json:"transitions"`
	}
	if err := t.client.Call(ctx, "GET", issuePath(on.Key)+"/transitions", nil, &possible); err != nil {
		return err
	}
	for _, transition := range possible.Transitions {
		if transition.To.Name == status {
			if err := t.client.Call(ctx, "POST", issuePath(on.Key)+"/transitions", map[string]any{"transition": map[string]string{"id": transition.ID}}, nil); err != nil {
				return err
			}
			on.Status = status
			return nil
		}
	}
	return fmt.Errorf("%s cannot go to the status %q: run mise run jira:setup", on.Key, status)
}

// signInTickets are those of one person, the newest first. The answer may be a few seconds old.
func (t *tickets) signInTickets(ctx context.Context, account string) ([]changed, error) {
	return t.query(ctx, fmt.Sprintf(`project = "%s" AND issuetype = "%s" AND assignee = "%s" ORDER BY created DESC`, t.project, jira.TypeLogin, account))
}

// createSignIn makes a ticket that only its assignee and the service see.
func (t *tickets) createSignIn(ctx context.Context, person, account string) (string, error) {
	var created struct {
		Key string `json:"key"`
	}
	err := t.client.Call(ctx, "POST", "/rest/api/3/issue", map[string]any{"fields": map[string]any{
		"project": map[string]string{"key": t.project}, "issuetype": map[string]string{"name": jira.TypeLogin},
		"summary": "Sign-in for " + person, "assignee": map[string]string{"accountId": account},
		"security": map[string]string{"name": jira.LevelPerson},
	}}, &created)
	return created.Key, err
}
