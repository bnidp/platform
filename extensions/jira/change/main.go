// change opens the order that the service in the cluster sent to .github/workflows/catalog.yaml and prints it as
// JSON when it is signed, fresh and valid for the catalog of this checkout. mise-tasks/catalog/change writes it.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/bnidp/platform/extensions/jira/request"
)

func requiredEnv(name string) (string, error) {
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("environment variable %s is not set", name)
	}
	return value, nil
}

func run(catalog io.Reader, out io.Writer) error {
	order, orderErr := requiredEnv("ORDER")
	signature, signatureErr := requiredEnv("SIGNATURE")
	encodedKey, keyErr := requiredEnv("JIRA_PUBLIC_KEY")
	if err := errors.Join(orderErr, signatureErr, keyErr); err != nil {
		return err
	}
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil {
		return fmt.Errorf("JIRA_PUBLIC_KEY is not base64: %w", err)
	}
	teams, err := request.ReadCatalog(catalog)
	if err != nil {
		return err
	}
	opened, err := request.Open(order, signature, ed25519.PublicKey(key), time.Now(), teams)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(opened)
}

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}
}
