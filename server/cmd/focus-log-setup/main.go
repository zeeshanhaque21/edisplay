// focus-log-setup is an explicit operator action, never a device endpoint.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"edisplay/internal/calendar"
	"edisplay/internal/scribe"
)

type receipt struct {
	CalendarID string `json:"calendar_id"`
	Account    string `json:"account"`
}

// The exclusive reservation remains after an ambiguous failure. An operator
// must inspect/reconcile that operation rather than blindly creating again.
func provision(path, account string, ensure func() (string, error)) (receipt, error) {
	var out receipt
	if _, err := os.Stat(path); err == nil {
		return out, errors.New("receipt already exists; inspect before provisioning again")
	}
	f, err := os.OpenFile(path+".pending", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return out, err
	}
	_, err = f.WriteString("Explicit Focus Log provisioning reserved before remote I/O.\n")
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return out, err
	}
	if closeErr != nil {
		return out, closeErr
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return out, err
	}
	defer directory.Close()
	if err := directory.Sync(); err != nil {
		return out, err
	}
	id, err := ensure()
	if err != nil || id == "" {
		return out, errors.New("provisioning unresolved; reservation retained")
	}
	out = receipt{CalendarID: id, Account: account}
	f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return receipt{}, err
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(out); err != nil {
		return receipt{}, err
	}
	if err := f.Sync(); err != nil {
		return receipt{}, err
	}
	return out, directory.Sync()
}

func run() error {
	clientPath := flag.String("client", "", "protected OAuth client JSON path")
	tokenPath := flag.String("token", "", "protected Calendar-only credential path")
	outputPath := flag.String("receipt", "", "exclusive non-secret provisioning receipt path")
	allowCreate := flag.Bool("allow-create", false, "explicitly authorize dedicated Focus Log calendar creation")
	flag.Parse()
	if !*allowCreate || *clientPath == "" || *tokenPath == "" || *outputPath == "" {
		return errors.New("explicit creation approval and all file paths are required")
	}
	for _, path := range []string{*clientPath, *tokenPath} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return errors.New("OAuth inputs must be owner-only regular files")
		}
	}
	var document struct {
		Installed *struct {
			ID     string `json:"client_id"`
			Secret string `json:"client_secret"`
		} `json:"installed"`
		Web *struct {
			ID     string `json:"client_id"`
			Secret string `json:"client_secret"`
		} `json:"web"`
	}
	file, err := os.Open(*clientPath)
	if err != nil {
		return errors.New("cannot open protected OAuth client")
	}
	err = json.NewDecoder(file).Decode(&document)
	file.Close()
	if err != nil {
		return errors.New("invalid OAuth client document")
	}
	client := document.Installed
	if client == nil {
		client = document.Web
	}
	if client == nil || client.ID == "" || client.Secret == "" {
		return errors.New("OAuth client is incomplete")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	const account = "zhaque.mail@gmail.com"
	cal, err := scribe.LoadCalendarCredentials(ctx, scribe.CredentialOptions{
		Path: *tokenPath, ClientID: client.ID, ClientSecret: client.Secret,
		ExpectedAccount: account,
	})
	if err != nil {
		return errors.New("Calendar credential verification failed; sensitive details withheld")
	}
	log := calendar.NewFocusLog(cal)
	out, err := provision(*outputPath, account, func() (string, error) { return log.Ensure(ctx) })
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Focus Log setup failed; inspect reservation and credential metadata, not token contents.")
		os.Exit(1)
	}
}
