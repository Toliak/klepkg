package initpkg

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/toliak/klepkg/internal/credential"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/repository"
)

var errNoAuthInput = errors.New("no input available for authentication prompt")

func (s *initState) materializeGit(label, dir string, repo model.Repository, locked model.LockedRepository, useLock bool) (model.LockedRepository, error) {
	stored, haveStored, err := credential.Load(s.topRoot, repo.URL)
	if err != nil {
		return model.LockedRepository{}, err
	}
	var auth *repository.Auth
	if haveStored {
		auth = &repository.Auth{Username: stored.Username, Password: stored.Secret}
	}
	entry, err := repository.MaterializeAt(s.ctx, dir, repo, locked, useLock, auth)
	if err == nil {
		return entry, nil
	}
	if !repository.IsAuthError(err) {
		return model.LockedRepository{}, err
	}

	cred, promptErr := promptGitCredential(s.reader, s.out, label, repo.URL, haveStored)
	if promptErr != nil {
		if errors.Is(promptErr, errNoAuthInput) {
			return model.LockedRepository{}, fmt.Errorf("%s requires authentication and no input is available: %w", label, err)
		}
		return model.LockedRepository{}, fmt.Errorf("%s: %w", label, promptErr)
	}
	auth = &repository.Auth{Username: cred.Username, Password: cred.Secret}
	entry, retryErr := repository.MaterializeAt(s.ctx, dir, repo, locked, useLock, auth)
	if retryErr != nil {
		return model.LockedRepository{}, retryErr
	}
	if err := credential.Save(s.topRoot, repo.URL, cred); err != nil {
		return model.LockedRepository{}, fmt.Errorf("save credentials for %s: %w", label, err)
	}
	return entry, nil
}

func promptGitCredential(reader *bufio.Reader, out io.Writer, label, source string, rejected bool) (credential.Credential, error) {
	if out == nil {
		out = io.Discard
	}
	fmt.Fprintf(out, "%s (%s) requires authentication\n", label, source)
	if rejected {
		fmt.Fprintln(out, "stored credentials were rejected")
	}
	fmt.Fprintln(out, "Authentication method:")
	fmt.Fprintln(out, "  1 - token")
	fmt.Fprintln(out, "  2 - username/password")
	fmt.Fprint(out, "method: ")
	choice, err := readAuthLine(reader)
	if err != nil {
		return credential.Credential{}, err
	}
	var method, secretLabel string
	switch strings.ToLower(strings.TrimSpace(choice)) {
	case "1", "token":
		method = credential.MethodToken
		secretLabel = "token"
	case "2", "basic", "password", "username/password":
		method = credential.MethodBasic
		secretLabel = "password"
	default:
		return credential.Credential{}, fmt.Errorf("invalid authentication method %q", choice)
	}
	fmt.Fprint(out, "username: ")
	username, err := readAuthLine(reader)
	if err != nil {
		return credential.Credential{}, err
	}
	if username == "" {
		return credential.Credential{}, errors.New("authentication username is empty")
	}
	fmt.Fprintf(out, "%s: ", secretLabel)
	secret, err := readAuthLine(reader)
	if err != nil {
		return credential.Credential{}, err
	}
	if secret == "" {
		return credential.Credential{}, fmt.Errorf("authentication %s is empty", secretLabel)
	}
	return credential.Credential{Method: method, Username: username, Secret: secret}, nil
}

func readAuthLine(reader *bufio.Reader) (string, error) {
	if reader == nil {
		return "", errNoAuthInput
	}
	line, err := reader.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) {
			if line != "" {
				return strings.TrimRight(line, "\r\n"), nil
			}
			return "", errNoAuthInput
		}
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
