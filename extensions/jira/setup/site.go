package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/bnidp/platform/extensions/jira/jira"
	"github.com/bnidp/platform/extensions/jira/request"
)

const customField = "com.atlassian.jira.plugin.system.customfieldtypes:"

type object = map[string]any

// site is a Jira as an administrator sees it.
type site struct {
	client   *jira.Client
	settings jira.Settings
	apply    bool
	out      io.Writer
}

// field is a custom field of the forms, with what the person who fills it in reads.
type field struct {
	name, description, kind, searcher string
}

var fields = []field{
	{jira.FieldTeam, "Lower case letters, digits and dashes, 3 to 20 characters. It cannot be changed later.", "textfield", "textsearcher"},
	{jira.FieldDescription, "Letters, digits, spaces and , . ( ) / -", "textfield", "textsearcher"},
	{jira.FieldMembers, "One person per line: name for sign-in, Display Name, admin or viewer, GitHub login or -, @mention in Jira. Whoever is mentioned gets the link for the first sign-in. To change a role: the name, admin or viewer. To remove a person: only the name.", "textarea", "textsearcher"},
	{jira.FieldApp, "Name of the image, the host and, unless apps share it, the repository.", "textfield", "textsearcher"},
	{jira.FieldRepository, "A new repository, or one that exists: read docs/onboarding.md first.", "select", "multiselectsearcher"},
	{jira.FieldFolder, "Only for a repository that several apps share: demo-apps/apps/payments-api", "textfield", "textsearcher"},
}

// input is a field as one issue type shows it. Jira's small dialog for a new ticket leaves out what is not required,
// so what a request cannot do without is. With more than three of them it opens the whole form.
type input struct {
	field    string
	required bool
	help     string
}

const (
	helpTeam   = "The name of your team, for example: payments"
	helpFolder = "Only for the answer 'Folder of an existing repository': the repository and the folder, for example: demo-apps/apps/invoices"
	helpPerson = "Name for sign-in, Display Name, admin or viewer, GitHub login or -, @mention in Jira. For example: carol, Carol Example, admin, carol-gh, @Carol. An admin changes what the team has, a viewer only sees it. "
)

// forms are the fields each issue type shows, below its summary.
var forms = map[string][]input{
	"Platform: new team": {
		{jira.FieldTeam, true, "A new name: lower case letters, digits and dashes, 3 to 20 characters. For example: payments. It cannot be changed later."},
		{jira.FieldDescription, true, "What the team does, in a few words. For example: Payments and invoices"},
		{jira.FieldMembers, true, helpPerson + "One person per line, at least one admin. Whoever is mentioned gets the link for the first sign-in."},
		{jira.FieldApp, false, "Only if you want a first app now: its name, for example: invoices. You can add apps later."},
		{jira.FieldRepository, false, "Only with an app: choose the template of the language you know."},
		{jira.FieldFolder, false, helpFolder},
	},
	"Platform: remove team": {{jira.FieldTeam, true, "The name of the team. Remove its apps first. Its databases are deleted with it."}},
	"Platform: add app": {
		{jira.FieldTeam, true, helpTeam},
		{jira.FieldApp, true, "The name of the new app: lower case letters, digits and dashes, 3 to 40 characters. For example: invoices"},
		{jira.FieldRepository, true, "For a new app choose the template of the language you know."},
		{jira.FieldFolder, false, helpFolder},
	},
	"Platform: remove app":    {{jira.FieldTeam, true, helpTeam}, {jira.FieldApp, true, "The name of the app, for example: invoices. The repository on GitHub stays."}},
	"Platform: add person":    {{jira.FieldTeam, true, helpTeam}, {jira.FieldMembers, true, helpPerson + "One person."}},
	"Platform: remove person": {{jira.FieldTeam, true, helpTeam}, {jira.FieldMembers, true, "Only the name for sign-in, for example: carol"}},
	"Platform: change role":   {{jira.FieldTeam, true, helpTeam}, {jira.FieldMembers, true, "The name for sign-in and the new role, admin or viewer. For example: carol, viewer. A team keeps at least one admin."}},
	jira.TypeLogin:            {},
}

func repositories() []string {
	answers := make([]string, 0, len(request.Templates)+2)
	for _, template := range request.Templates {
		answers = append(answers, jira.RepositoryNew+template)
	}
	return append(answers, jira.RepositoryExisting, jira.RepositoryFolder)
}

// ensure returns the number of an object, which it creates when it does not exist. Without apply it only says so,
// and the number is empty.
func (s site) ensure(kind, name string, id string, create func() (string, error)) (string, error) {
	if id != "" {
		return id, nil
	}
	if !s.apply {
		fmt.Fprintf(s.out, "would create %s %q\n", kind, name)
		return "", nil
	}
	id, err := create()
	if err != nil {
		return "", fmt.Errorf("create %s %q: %w", kind, name, err)
	}
	fmt.Fprintf(s.out, "created %s %q\n", kind, name)
	return id, nil
}

// named is what lists of Jira have in common. Numbers come with and without quotes.
type named struct {
	ID    any    `json:"id"`
	Name  string `json:"name"`
	Value string `json:"value"`
	// Of a field.
	Description string `json:"description"`
	Scope       *struct {
		Type string `json:"type"`
	} `json:"scope"`
}

func text(id any) string {
	if number, ok := id.(float64); ok {
		return strconv.FormatFloat(number, 'f', -1, 64)
	}
	return fmt.Sprint(id)
}

// list reads all pages of a list.
func (s site) list(ctx context.Context, path string) ([]named, error) {
	var all []named
	for {
		var page struct {
			Values []named `json:"values"`
			IsLast bool    `json:"isLast"`
		}
		if err := s.client.Call(ctx, "GET", fmt.Sprintf("%s?maxResults=50&startAt=%d", path, len(all)), nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Values...)
		if page.IsLast || len(page.Values) == 0 {
			return all, nil
		}
	}
}

// find returns the number of the one entry with this name that is not another project's own, or nothing.
func find(entries []named, name string) (string, error) {
	id := ""
	for _, entry := range entries {
		if (entry.Name != name && entry.Value != name) || (entry.Scope != nil && entry.Scope.Type == "PROJECT") {
			continue
		}
		if id != "" {
			return "", fmt.Errorf("the site has more than one %q: rename the one that is not of the platform", name)
		}
		id = text(entry.ID)
	}
	return id, nil
}

func (s site) create(ctx context.Context, path string, body object) (string, error) {
	var created object
	if err := s.client.Call(ctx, "POST", path, body, &created); err != nil {
		return "", err
	}
	for _, key := range []string{"id", "issueTypeSchemeId", "issueSecuritySchemeId"} {
		if created[key] != nil {
			return text(created[key]), nil
		}
	}
	return "", fmt.Errorf("the answer to POST %s has no number", path)
}

// ensureListed is ensure for what one paged list knows by its name.
func (s site) ensureListed(ctx context.Context, kind, name, path string, body object) (string, error) {
	listed := path
	// The one list without pages.
	if strings.HasSuffix(path, "/issuesecurityschemes") {
		listed += "/search"
	}
	entries, err := s.list(ctx, listed)
	if err != nil {
		return "", err
	}
	id, err := find(entries, name)
	if err != nil {
		return "", err
	}
	body["name"] = name
	return s.ensure(kind, name, id, func() (string, error) { return s.create(ctx, path, body) })
}

func (s site) ensureFields(ctx context.Context) (map[string]string, error) {
	existing, err := s.list(ctx, "/rest/api/3/field/search")
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, f := range fields {
		id, err := find(existing, f.name)
		if err != nil {
			return nil, err
		}
		ids[f.name], err = s.ensure("field", f.name, id, func() (string, error) {
			return s.create(ctx, "/rest/api/3/field", object{"name": f.name, "description": f.description,
				"type": customField + f.kind, "searcherKey": customField + f.searcher})
		})
		if err != nil {
			return nil, err
		}
		if err := s.describeField(ctx, existing, id, f); err != nil {
			return nil, err
		}
	}
	return ids, s.ensureOptions(ctx, ids[jira.FieldRepository])
}

// describeField brings what an existing field says about itself up to date.
func (s site) describeField(ctx context.Context, existing []named, id string, wanted field) error {
	i := slices.IndexFunc(existing, func(f named) bool { return text(f.ID) == id })
	if i < 0 || existing[i].Description == wanted.description {
		return nil
	}
	_, err := s.ensure("description of the field", wanted.name, "", func() (string, error) {
		return id, s.client.Call(ctx, "PUT", "/rest/api/3/field/"+id, object{"description": wanted.description}, nil)
	})
	return err
}

// ensureFieldScheme: Jira offers a field only in projects whose field scheme has it. Returns the number of the scheme.
func (s site) ensureFieldScheme(ctx context.Context, fieldIDs map[string]string) (string, error) {
	const path = "/rest/api/3/config/fieldschemes"
	scheme, err := s.ensureListed(ctx, "field scheme", s.settings.Project+" requests", path, object{"description": "Fields of the requests to the platform"})
	if err != nil || scheme == "" {
		return scheme, err
	}
	number, err := strconv.Atoi(scheme)
	if err != nil {
		return "", fmt.Errorf("the field scheme has number %q: %w", scheme, err)
	}
	var associated []struct {
		ID string `json:"fieldId"`
	}
	for {
		var page struct {
			Values []struct {
				ID string `json:"fieldId"`
			} `json:"values"`
			IsLast bool `json:"isLast"`
		}
		if err := s.client.Call(ctx, "GET", fmt.Sprintf("%s/%s/fields?maxResults=50&startAt=%d", path, scheme, len(associated)), nil, &page); err != nil {
			return "", err
		}
		associated = append(associated, page.Values...)
		if page.IsLast || len(page.Values) == 0 {
			break
		}
	}
	for _, name := range slices.Sorted(maps.Keys(fieldIDs)) {
		id := fieldIDs[name]
		if slices.ContainsFunc(associated, func(f struct {
			ID string `json:"fieldId"`
		}) bool {
			return f.ID == id
		}) {
			continue
		}
		if _, err := s.ensure("field of the field scheme", name, "", func() (string, error) {
			return id, s.client.Call(ctx, "PUT", path+"/fields", object{id: []object{{"schemeIds": []int{number}}}}, nil)
		}); err != nil {
			return "", err
		}
	}
	return scheme, nil
}

// describeInputs says for every issue type which fields it needs and what to write there. It is said again on every
// run: Jira has no list of it, and saying it twice changes nothing.
func (s site) describeInputs(ctx context.Context, scheme string, types, fieldIDs map[string]string) error {
	if !s.apply {
		fmt.Fprintln(s.out, "would say which fields each issue type needs, and what to write there")
		return nil
	}
	number, err := strconv.Atoi(scheme)
	if err != nil {
		return fmt.Errorf("the field scheme has number %q: %w", scheme, err)
	}
	perField := map[string][]object{}
	for issueType, inputs := range forms {
		id, err := strconv.Atoi(types[issueType])
		if err != nil {
			return fmt.Errorf("issue type %q has number %q: %w", issueType, types[issueType], err)
		}
		for _, in := range inputs {
			field := fieldIDs[in.field]
			perField[field] = append(perField[field], object{"workTypeId": id, "isRequired": in.required, "description": in.help})
		}
	}
	body := object{}
	for field, perType := range perField {
		body[field] = []object{{"schemeIds": []int{number}, "workTypeParameters": perType}}
	}
	var answer struct {
		Results []struct {
			FieldID string `json:"fieldId"`
			Success bool   `json:"success"`
		} `json:"results"`
	}
	if err := s.client.Call(ctx, "PUT", "/rest/api/3/config/fieldschemes/fields/parameters", body, &answer); err != nil {
		return err
	}
	for _, result := range answer.Results {
		if !result.Success {
			return fmt.Errorf("jira did not take what the forms say about field %s", result.FieldID)
		}
	}
	return nil
}

func (s site) ensureOptions(ctx context.Context, field string) error {
	if field == "" {
		return nil
	}
	contexts, err := s.list(ctx, "/rest/api/3/field/"+field+"/context")
	if err != nil {
		return err
	}
	if len(contexts) != 1 {
		return fmt.Errorf("field %q has %d contexts, want the one it was made with", jira.FieldRepository, len(contexts))
	}
	path := "/rest/api/3/field/" + field + "/context/" + text(contexts[0].ID) + "/option"
	options, err := s.list(ctx, path)
	if err != nil {
		return err
	}
	for _, answer := range repositories() {
		id, err := find(options, answer)
		if err != nil {
			return err
		}
		if _, err := s.ensure("answer", answer, id, func() (string, error) {
			return answer, s.client.Call(ctx, "POST", path, object{"options": []object{{"value": answer}}}, nil)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s site) ensureTypes(ctx context.Context) (map[string]string, error) {
	var existing []named
	if err := s.client.Call(ctx, "GET", "/rest/api/3/issuetype", nil, &existing); err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(forms)) {
		id, err := find(existing, name)
		if err != nil {
			return nil, err
		}
		ids[name], err = s.ensure("issue type", name, id, func() (string, error) {
			return s.create(ctx, "/rest/api/3/issuetype", object{"name": name, "type": "standard", "description": "A request to the internal developer platform"})
		})
		if err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// typesOf returns the issue types a scheme has already, from one of Jira's lists of mappings.
func (s site) typesOf(ctx context.Context, path, parameter, scheme string) ([]string, error) {
	var types []string
	for {
		var page struct {
			Values []struct {
				IssueType string `json:"issueTypeId"`
			} `json:"values"`
			IsLast bool `json:"isLast"`
		}
		if err := s.client.Call(ctx, "GET", fmt.Sprintf("%s?%s=%s&maxResults=50&startAt=%d", path, parameter, scheme, len(types)), nil, &page); err != nil {
			return nil, err
		}
		for _, value := range page.Values {
			types = append(types, value.IssueType)
		}
		if page.IsLast || len(page.Values) == 0 {
			return types, nil
		}
	}
}

// ensureTypeScheme: a project offers the issue types of its scheme. One that came later is added to it.
func (s site) ensureTypeScheme(ctx context.Context, types map[string]string) (string, error) {
	const path = "/rest/api/3/issuetypescheme"
	scheme, err := s.ensureListed(ctx, "issue type scheme", s.settings.Project+" requests", path,
		object{"issueTypeIds": slices.Sorted(maps.Values(types)), "defaultIssueTypeId": types["Platform: add app"]})
	if err != nil || scheme == "" {
		return scheme, err
	}
	present, err := s.typesOf(ctx, path+"/mapping", "issueTypeSchemeId", scheme)
	if err != nil {
		return "", err
	}
	for _, name := range slices.Sorted(maps.Keys(types)) {
		if slices.Contains(present, types[name]) {
			continue
		}
		if _, err := s.ensure("issue type of the scheme", name, "", func() (string, error) {
			return name, s.client.Call(ctx, "PUT", path+"/"+scheme+"/issuetype", object{"issueTypeIds": []string{types[name]}}, nil)
		}); err != nil {
			return "", err
		}
	}
	return scheme, nil
}

// ensureScreen makes the form of one issue type and returns the number of its screen scheme.
func (s site) ensureScreen(ctx context.Context, issueType string, fieldIDs map[string]string) (string, error) {
	name := s.settings.Project + " " + issueType
	screen, err := s.ensureListed(ctx, "screen", name, "/rest/api/3/screens", object{})
	if err != nil {
		return "", err
	}
	if screen != "" {
		if err := s.ensureScreenFields(ctx, screen, name, issueType, fieldIDs); err != nil {
			return "", err
		}
	}
	number, err := strconv.Atoi("0" + screen)
	if err != nil {
		return "", fmt.Errorf("screen %q has number %q: %w", name, screen, err)
	}
	return s.ensureListed(ctx, "screen scheme", name, "/rest/api/3/screenscheme", object{"screens": object{"default": number}})
}

func (s site) ensureScreenFields(ctx context.Context, screen, name, issueType string, fieldIDs map[string]string) error {
	tabsPath := "/rest/api/3/screens/" + screen + "/tabs"
	var tabs []named
	if err := s.client.Call(ctx, "GET", tabsPath, nil, &tabs); err != nil {
		return err
	}
	if len(tabs) == 0 {
		return fmt.Errorf("screen %q has no tab", name)
	}
	path := tabsPath + "/" + text(tabs[0].ID) + "/fields"
	var shown []named
	if err := s.client.Call(ctx, "GET", path, nil, &shown); err != nil {
		return err
	}
	wanted := []string{"summary"}
	for _, shown := range forms[issueType] {
		wanted = append(wanted, fieldIDs[shown.field])
	}
	if issueType == jira.TypeLogin {
		wanted = append(wanted, "assignee", "security")
	}
	for _, id := range wanted {
		if slices.ContainsFunc(shown, func(f named) bool { return text(f.ID) == id }) {
			continue
		}
		if _, err := s.ensure("field of screen "+name, id, "", func() (string, error) {
			return id, s.client.Call(ctx, "POST", path, object{"fieldId": id}, nil)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s site) ensureScreens(ctx context.Context, types, fieldIDs map[string]string) (string, error) {
	const path = "/rest/api/3/issuetypescreenscheme"
	mappings, screenOf := []object{}, map[string]string{}
	for _, issueType := range slices.Sorted(maps.Keys(forms)) {
		scheme, err := s.ensureScreen(ctx, issueType, fieldIDs)
		if err != nil {
			return "", err
		}
		if len(mappings) == 0 {
			mappings = append(mappings, object{"issueTypeId": "default", "screenSchemeId": scheme})
		}
		mappings = append(mappings, object{"issueTypeId": types[issueType], "screenSchemeId": scheme})
		screenOf[issueType] = scheme
	}
	all, err := s.ensureListed(ctx, "issue type screen scheme", s.settings.Project+" requests", path, object{"issueTypeMappings": mappings})
	if err != nil || all == "" {
		return all, err
	}
	present, err := s.typesOf(ctx, path+"/mapping", "issueTypeScreenSchemeId", all)
	if err != nil {
		return "", err
	}
	for _, issueType := range slices.Sorted(maps.Keys(screenOf)) {
		if slices.Contains(present, types[issueType]) {
			continue
		}
		if _, err := s.ensure("screen of the issue type", issueType, "", func() (string, error) {
			return all, s.client.Call(ctx, "PUT", path+"/"+all+"/mapping",
				object{"issueTypeMappings": []object{{"issueTypeId": types[issueType], "screenSchemeId": screenOf[issueType]}}}, nil)
		}); err != nil {
			return "", err
		}
	}
	return all, nil
}

// ensureWorkflow: every status can be reached from every other one, and only the service has the right to move a
// ticket. So a status says what the service knows, and is never an input.
func (s site) ensureWorkflow(ctx context.Context) (string, error) {
	name := s.settings.Project + " requests"
	workflows, err := s.list(ctx, "/rest/api/3/workflows/search")
	if err != nil {
		return "", err
	}
	existing, err := find(workflows, name)
	if err != nil {
		return "", err
	}
	statuses, err := s.list(ctx, "/rest/api/3/statuses/search")
	if err != nil {
		return "", err
	}
	if _, err := s.ensure("workflow", name, existing, func() (string, error) {
		body, err := workflow(name, statuses)
		if err != nil {
			return "", err
		}
		return name, s.client.Call(ctx, "POST", "/rest/api/3/workflows/create", body, nil)
	}); err != nil {
		return "", err
	}
	return s.ensureListed(ctx, "workflow scheme", name, "/rest/api/3/workflowscheme", object{"defaultWorkflow": name})
}

func workflow(name string, existing []named) (object, error) {
	wanted := []struct{ name, category string }{
		{jira.StatusNew, "TODO"}, {jira.StatusWaiting, "TODO"}, {jira.StatusFix, "TODO"},
		{jira.StatusProgress, "IN_PROGRESS"}, {jira.StatusDone, "DONE"}, {jira.StatusRejected, "DONE"},
	}
	statuses, used, transitions := []object{}, []object{}, []object{}
	for i, status := range wanted {
		reference := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		entry := object{"name": status.name, "statusCategory": status.category, "statusReference": reference, "description": ""}
		id, err := find(existing, status.name)
		if err != nil {
			return nil, err
		}
		if id != "" {
			entry["id"] = id
		}
		statuses = append(statuses, entry)
		used = append(used, object{"statusReference": reference, "layout": object{"x": 100 + 200*i, "y": 0}, "properties": object{}})
		if i == 0 {
			transitions = append(transitions, object{"id": "1", "name": "Create", "type": "INITIAL", "toStatusReference": reference, "links": []object{}})
		}
		transitions = append(transitions, object{"id": strconv.Itoa(10*i + 11), "name": status.name, "type": "GLOBAL", "toStatusReference": reference, "links": []object{}})
	}
	return object{"scope": object{"type": "GLOBAL"}, "statuses": statuses, "workflows": []object{{
		"name": name, "description": "Requests to the platform", "statuses": used, "transitions": transitions,
		"startPointLayout": object{"x": 0, "y": 0}}}}, nil
}

// grants are the rights in the project. What is not here nobody has, administrators of the site included, until they
// change the scheme.
func grants(bot, administrators string) []object {
	users := object{"type": "applicationRole"}
	service := object{"type": "user", "parameter": bot}
	reporter := object{"type": "reporter"}
	admins := object{"type": "projectRole", "parameter": administrators}
	all := []object{}
	add := func(holder object, permissions ...string) {
		for _, permission := range permissions {
			all = append(all, object{"permission": permission, "holder": holder})
		}
	}
	add(users, "BROWSE_PROJECTS", "CREATE_ISSUES", "ADD_COMMENTS", "EDIT_OWN_COMMENTS", "DELETE_OWN_COMMENTS", "ASSIGNABLE_USER")
	add(reporter, "EDIT_ISSUES")
	add(service, "EDIT_ISSUES", "TRANSITION_ISSUES", "ASSIGN_ISSUES", "SET_ISSUE_SECURITY")
	add(admins, "ADMINISTER_PROJECTS", "DELETE_ISSUES")
	return all
}

func (s site) ensurePermissions(ctx context.Context, bot string) (string, error) {
	var roles []named
	if err := s.client.Call(ctx, "GET", "/rest/api/3/role", nil, &roles); err != nil {
		return "", err
	}
	administrators, err := find(roles, "Administrators")
	if err != nil {
		return "", err
	}
	if administrators == "" {
		return "", errors.New("the site has no project role Administrators")
	}
	var existing struct {
		Schemes []named `json:"permissionSchemes"`
	}
	const path = "/rest/api/3/permissionscheme"
	if err := s.client.Call(ctx, "GET", path, nil, &existing); err != nil {
		return "", err
	}
	name := s.settings.Project + " requests"
	id, err := find(existing.Schemes, name)
	if err != nil {
		return "", err
	}
	body := object{"name": name, "permissions": grants(bot, administrators)}
	if id == "" {
		return s.ensure("permission scheme", name, "", func() (string, error) { return s.create(ctx, path, body) })
	}
	return id, s.repairPermissions(ctx, path+"/"+id, name, body)
}

// repairPermissions: the approvals are worth as much as these rights, so what was changed by hand is changed back.
func (s site) repairPermissions(ctx context.Context, path, name string, wanted object) error {
	var actual struct {
		Permissions []struct {
			Permission string `json:"permission"`
			Holder     struct {
				Type      string `json:"type"`
				Parameter string `json:"parameter"`
			} `json:"holder"`
		} `json:"permissions"`
	}
	if err := s.client.Call(ctx, "GET", path+"?expand=permissions", nil, &actual); err != nil {
		return err
	}
	have, want := []string{}, []string{}
	for _, grant := range actual.Permissions {
		have = append(have, fmt.Sprintf("%s %s %s", grant.Permission, grant.Holder.Type, grant.Holder.Parameter))
	}
	for _, grant := range wanted["permissions"].([]object) {
		holder := grant["holder"].(object)
		parameter, _ := holder["parameter"].(string)
		want = append(want, fmt.Sprintf("%s %s %s", grant["permission"], holder["type"], parameter))
	}
	slices.Sort(have)
	slices.Sort(want)
	if slices.Equal(have, want) {
		return nil
	}
	_, err := s.ensure("rights again in permission scheme", name, "", func() (string, error) {
		return name, s.client.Call(ctx, "PUT", path, wanted, nil)
	})
	return err
}

func (s site) ensureSecurity(ctx context.Context, bot string) (string, error) {
	name := s.settings.Project + " requests"
	id, err := s.ensureListed(ctx, "issue security scheme", name, "/rest/api/3/issuesecurityschemes", object{
		"description": "Who sees the link for a sign-in",
		"levels": []object{{"name": jira.LevelPerson, "description": "The assignee and the service", "isDefault": false,
			"members": []object{{"type": "assignee"}, {"type": "user", "parameter": bot}}}}})
	if err != nil || id == "" {
		return id, err
	}
	return id, s.checkSecurity(ctx, id, bot)
}

// checkSecurity refuses to go on when somebody else was let in.
func (s site) checkSecurity(ctx context.Context, scheme, bot string) error {
	var members struct {
		Values []struct {
			Holder struct {
				Type      string `json:"type"`
				Parameter string `json:"parameter"`
				User      struct {
					AccountID string `json:"accountId"`
				} `json:"user"`
			} `json:"holder"`
		} `json:"values"`
	}
	if err := s.client.Call(ctx, "GET", "/rest/api/3/issuesecurityschemes/"+scheme+"/members?maxResults=50", nil, &members); err != nil {
		return err
	}
	assignee, service := false, false
	for _, member := range members.Values {
		switch {
		case member.Holder.Type == "assignee":
			assignee = true
		case member.Holder.Type == "user" && (member.Holder.User.AccountID == bot || member.Holder.Parameter == bot):
			service = true
		default:
			return fmt.Errorf("security level %q lets in another %s: remove it in Jira", jira.LevelPerson, member.Holder.Type)
		}
	}
	if !assignee || !service {
		return fmt.Errorf("security level %q must have the assignee and the account of the service", jira.LevelPerson)
	}
	return nil
}

// ensureMails: a comment that is edited sends no mail. The service writes a link into a comment only by editing it.
func (s site) ensureMails(ctx context.Context) (string, error) {
	event := func(id string, receivers ...object) object {
		return object{"event": object{"id": id}, "notifications": receivers}
	}
	const created, assigned, commented = "1", "3", "6"
	assignee, reporter := object{"notificationType": "CurrentAssignee"}, object{"notificationType": "Reporter"}
	return s.ensureListed(ctx, "notification scheme", s.settings.Project+" requests", "/rest/api/3/notificationscheme", object{
		"notificationSchemeEvents": []object{
			event(created, object{"notificationType": "Group", "parameter": s.settings.ApproverGroup}),
			event(assigned, assignee),
			event(commented, assignee, reporter, object{"notificationType": "AllWatchers"}),
		}})
}

func (s site) checkApprovers(ctx context.Context) error {
	var members struct {
		Total int `json:"total"`
	}
	if err := s.client.Call(ctx, "GET", "/rest/api/3/group/member?groupname="+url.QueryEscape(s.settings.ApproverGroup), nil, &members); err != nil {
		return fmt.Errorf("read approverGroup %q, which must exist: %w", s.settings.ApproverGroup, err)
	}
	fmt.Fprintf(s.out, "%d people approve (group %q)\n", members.Total, s.settings.ApproverGroup)
	if members.Total == 0 {
		return fmt.Errorf("nobody is in approverGroup %q", s.settings.ApproverGroup)
	}
	return nil
}

func (s site) setup(ctx context.Context, bot string) error {
	if err := s.checkApprovers(ctx); err != nil {
		return err
	}
	fieldIDs, err := s.ensureFields(ctx)
	if err != nil {
		return err
	}
	types, err := s.ensureTypes(ctx)
	if err != nil {
		return err
	}
	typeScheme, err := s.ensureTypeScheme(ctx, types)
	if err != nil {
		return err
	}
	screens, screensErr := s.ensureScreens(ctx, types, fieldIDs)
	if screensErr != nil {
		return screensErr
	}
	workflows, workflowErr := s.ensureWorkflow(ctx)
	if workflowErr != nil {
		return workflowErr
	}
	fieldScheme, fieldSchemeErr := s.ensureFieldScheme(ctx, fieldIDs)
	if fieldSchemeErr != nil {
		return fieldSchemeErr
	}
	permissions, permissionsErr := s.ensurePermissions(ctx, bot)
	if permissionsErr != nil {
		return permissionsErr
	}
	security, securityErr := s.ensureSecurity(ctx, bot)
	if securityErr != nil {
		return securityErr
	}
	mails, mailsErr := s.ensureMails(ctx)
	if mailsErr != nil {
		return mailsErr
	}
	if err := s.ensureProject(ctx, map[string]string{
		"issueTypeScheme": typeScheme, "issueTypeScreenScheme": screens, "workflowScheme": workflows, "fieldScheme": fieldScheme,
		"permissionScheme": permissions, "issueSecurityScheme": security, "notificationScheme": mails,
	}); err != nil {
		return err
	}
	if err := s.describeInputs(ctx, fieldScheme, types, fieldIDs); err != nil {
		return err
	}
	// Jira adds rights for its own apps and roles when a scheme gets its first project.
	_, err = s.ensurePermissions(ctx, bot)
	return err
}

func (s site) ensureProject(ctx context.Context, schemes map[string]string) error {
	key, id := s.settings.Project, ""
	var existing named
	err := s.client.Call(ctx, "GET", "/rest/api/3/project/"+key, nil, &existing)
	switch {
	case err == nil:
		id = text(existing.ID)
	case !jira.IsStatus(err, 404):
		return err
	}
	if id != "" {
		return s.checkProject(ctx, id, schemes)
	}
	var admin struct {
		AccountID string `json:"accountId"`
	}
	if err := s.client.Call(ctx, "GET", "/rest/api/3/myself", nil, &admin); err != nil {
		return err
	}
	body := object{"key": key, "name": "Platform requests", "projectTypeKey": "software", "leadAccountId": admin.AccountID,
		"assigneeType": "UNASSIGNED", "description": "Teams, people and apps of the internal developer platform"}
	for name, scheme := range schemes {
		number, err := strconv.Atoi("0" + scheme)
		if err != nil {
			return fmt.Errorf("%s has number %q: %w", name, scheme, err)
		}
		body[name] = number
	}
	_, err = s.ensure("project", key, "", func() (string, error) { return s.create(ctx, "/rest/api/3/project", body) })
	return err
}

// checkProject: a project of this key that uses other rights is somebody else's.
func (s site) checkProject(ctx context.Context, id string, schemes map[string]string) error {
	var permissions, security named
	if err := s.client.Call(ctx, "GET", "/rest/api/3/project/"+id+"/permissionscheme", nil, &permissions); err != nil {
		return err
	}
	if err := s.client.Call(ctx, "GET", "/rest/api/3/project/"+id+"/issuesecuritylevelscheme", nil, &security); err != nil {
		return err
	}
	if text(permissions.ID) != schemes["permissionScheme"] || text(security.ID) != schemes["issueSecurityScheme"] {
		return fmt.Errorf("project %s has other rights than this setup makes: choose another key, or give it the schemes %q", s.settings.Project, s.settings.Project+" requests")
	}
	projects, err := s.list(ctx, "/rest/api/3/config/fieldschemes/"+schemes["fieldScheme"]+"/projects")
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(projects, func(p named) bool { return text(p.ID) == id }) {
		number, err := strconv.Atoi(id)
		if err != nil {
			return fmt.Errorf("project %s has number %q: %w", s.settings.Project, id, err)
		}
		if _, err := s.ensure("project of the field scheme", s.settings.Project, "", func() (string, error) {
			return id, s.client.Call(ctx, "PUT", "/rest/api/3/config/fieldschemes/projects",
				object{schemes["fieldScheme"]: object{"projectIds": []int{number}}}, nil)
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(s.out, "project %s is ready: %s/browse/%s\n", s.settings.Project, s.settings.Site, s.settings.Project)
	return nil
}
