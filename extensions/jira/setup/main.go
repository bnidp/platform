// setup makes the project for requests on a site of Jira Cloud: its fields, issue types, screens, workflow, rights,
// security level and mails. It changes nothing that it did not make, except that it brings the rights of the
// project back to what they are here. docs/jira.md says what it needs and why.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/bnidp/platform/extensions/jira/jira"
)

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 3 || (args[2] != "plan" && args[2] != "apply") {
		return errors.New("usage: setup <directory of the service> <directory of an administrator> plan|apply")
	}
	settings, err := jira.ReadSettings(args[0])
	if err != nil {
		return err
	}
	service, serviceErr := jira.ReadAuthorization(args[0])
	admin, adminErr := jira.ReadAuthorization(args[1])
	if err := errors.Join(serviceErr, adminErr); err != nil {
		return err
	}
	ignore := func(int) {}
	s := site{
		client:   jira.NewClient(settings.Site, admin, ignore, jira.Wait),
		settings: settings, apply: args[2] == "apply", out: out,
	}
	var bot struct {
		AccountID string `json:"accountId"`
	}
	if err := jira.NewClient(settings.API, service, ignore, jira.Wait).Call(ctx, "GET", "/rest/api/3/myself", nil, &bot); err != nil {
		return fmt.Errorf("ask Jira who the service is: %w", err)
	}
	return s.setup(ctx, bot.AccountID)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		var refused *jira.StatusError
		if errors.As(err, &refused) {
			fmt.Fprintln(os.Stderr, "Jira answered:", refused.Body)
		}
		os.Exit(1)
	}
}
