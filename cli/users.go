package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/fromix-de/libgate/config"
	"github.com/fromix-de/libgate/store"
	"github.com/fromix-de/libgate/validate"
	"github.com/fromix-de/libgate/webui"
)

// printPasswordHash asks for a password and prints its bcrypt hash.
func printPasswordHash(cfg config.Base) error {
	hash, err := askPassword("Password: ", cfg)
	if err != nil {
		return err
	}
	fmt.Println(hash)
	return nil
}

// addUser asks for a password and creates a user of the web interface. open
// opens the database; it is called after all input was checked.
func addUser(cfg config.Base, name, roleName string, open func(context.Context) (*store.Store, error)) error {
	username, role, err := parseUser(name, roleName)
	if err != nil {
		return err
	}
	hash, err := askPassword("Password for "+username+": ", cfg)
	if err != nil {
		return err
	}
	return createUser(username, role, hash, open)
}

// addUserWithHash creates a user of the web interface with a bcrypt hash
// read from the first line of stdin instead of a password, e.g. from an
// installation image that keeps only the hash. The cost of the hash must be
// at least the configured auth.bcrypt_cost.
func addUserWithHash(cfg config.Base, name, roleName string, open func(context.Context) (*store.Store, error)) error {
	username, role, err := parseUser(name, roleName)
	if err != nil {
		return err
	}
	hash, err := readLine()
	if err != nil {
		return err
	}
	if err := checkHash(hash, cfg.Auth.BcryptCost); err != nil {
		return err
	}
	return createUser(username, role, hash, open)
}

// checkHash accepts a bcrypt hash with at least the given cost.
func checkHash(hash string, minCost int) error {
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil {
		return fmt.Errorf("not a bcrypt hash: %w", err)
	}
	if cost < minCost {
		return fmt.Errorf("bcrypt cost %d is below auth.bcrypt_cost %d", cost, minCost)
	}
	return nil
}

func parseUser(name, roleNames string) (string, store.Roles, error) {
	username, err := validate.Username(name)
	if err != nil {
		return "", "", err
	}
	roles, err := store.ParseRoles(roleNames)
	if err != nil {
		return "", "", err
	}
	return username, roles, nil
}

// createUser stores the user; open is called only now, after all input was
// checked.
func createUser(username string, roles store.Roles, hash string, open func(context.Context) (*store.Store, error)) error {
	ctx := context.Background()
	db, err := open(ctx)
	if err != nil {
		return err
	}
	createErr := db.InTx(ctx, func(q store.Queries) error {
		if _, err := q.CreateUser(ctx, username, hash, roles, time.Now()); err != nil {
			return err
		}
		return audit(ctx, q, "user.create", fmt.Sprintf("%s role=%s", username, roles))
	})
	if errors.Is(createErr, store.ErrConflict) {
		createErr = fmt.Errorf("user %q already exists", username)
	}
	if err := errors.Join(createErr, db.Close()); err != nil {
		return err
	}
	fmt.Printf("user %s (%s) created\n", username, roles)
	return nil
}

// resetSecondFactor switches the second factor of a user off, for somebody
// who has lost the device and the recovery codes.
func resetSecondFactor(name string, open func(context.Context) (*store.Store, error)) error {
	ctx := context.Background()
	db, err := open(ctx)
	if err != nil {
		return err
	}
	resetErr := db.InTx(ctx, func(q store.Queries) error {
		user, err := q.UserByName(ctx, name)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("user %q does not exist", name)
		}
		if err != nil {
			return err
		}
		if !user.SecondFactor() {
			return fmt.Errorf("user %q has no second factor", name)
		}
		if err = q.DeleteSecondFactor(ctx, user.ID); err != nil {
			return err
		}
		return audit(ctx, q, "user.second_factor.reset", name)
	})
	if err := errors.Join(resetErr, db.Close()); err != nil {
		return err
	}
	fmt.Printf("second factor of user %s switched off\n", name)
	return nil
}

// audit records an action of somebody with access to the console.
func audit(ctx context.Context, q store.Queries, action, details string) error {
	return q.AddAudit(ctx, store.AuditEntry{Time: time.Now(), Username: "console", Action: action, Details: details})
}

func askPassword(prompt string, cfg config.Base) (string, error) {
	password, err := readPassword(prompt, cfg.Auth.MinPasswordLength)
	if err != nil {
		return "", err
	}
	return webui.HashPassword(password, cfg.Auth.BcryptCost)
}
