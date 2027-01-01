// Package op connects to 1Password with a service account.
package op

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/1password/onepassword-sdk-go"
)

// Credentials has the service account token from each source.
type Credentials struct {
	Token string `env:"OP_SERVICE_ACCOUNT_TOKEN"`
	// FileToken is the content of the file that the variable names.
	FileToken string `env:"OP_SERVICE_ACCOUNT_TOKEN_FILE,file"`
}

// resolve prefers the token to the token file.
func (c Credentials) resolve() (string, error) {
	for _, token := range []string{c.Token, c.FileToken} {
		if token = strings.TrimSpace(token); token != "" {
			return token, nil
		}
	}

	return "", errors.New("no service account token: set OP_SERVICE_ACCOUNT_TOKEN or OP_SERVICE_ACCOUNT_TOKEN_FILE")
}

// Client reads the vaults of a service account.
type Client struct{ sdk *onepassword.Client }

// NewClient connects to 1Password.
func NewClient(ctx context.Context, creds Credentials, version string) (*Client, error) {
	token, err := creds.resolve()
	if err != nil {
		return nil, err
	}

	sdk, err := onepassword.NewClient(ctx,
		onepassword.WithServiceAccountToken(token),
		onepassword.WithIntegrationInfo("pasha", version))
	if err != nil {
		return nil, fmt.Errorf("1password: %w", err)
	}

	return &Client{sdk}, nil
}

// Resolve returns the secret that a reference selects.
func (c *Client) Resolve(ctx context.Context, ref string) (string, error) {
	return c.sdk.Secrets().Resolve(ctx, ref)
}

// SSHKeys returns the references of the private keys in all vaults that the
// service account can read.
func (c *Client) SSHKeys(ctx context.Context) ([]string, error) {
	vaults, err := c.sdk.Vaults().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the vaults: %w", err)
	}

	vaultNames := make([]entry, 0, len(vaults))
	for _, v := range vaults {
		vaultNames = append(vaultNames, entry{v.ID, v.Title})
	}

	var refs []string

	for i, vault := range referenceNames(vaultNames) {
		items, err := c.sdk.Items().List(ctx, vaults[i].ID)
		if err != nil {
			return nil, fmt.Errorf("list the items of the vault %s: %w", vaults[i].Title, err)
		}

		// A title is unique only when no item of any category has it.
		names := make([]entry, 0, len(items))
		for _, item := range items {
			names = append(names, entry{item.ID, item.Title})
		}

		for j, name := range referenceNames(names) {
			if items[j].Category == onepassword.ItemCategorySSHKey {
				refs = append(refs, "op://"+vault+"/"+name+"/private key")
			}
		}
	}

	return refs, nil
}
