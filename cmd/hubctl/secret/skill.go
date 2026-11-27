package secret

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/letya999/h-hub/cmd/hubctl/operator"
	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

func skillCredentialClient(owner, space, operation string) (*cv1.Client, error) {
	token, err := operator.Token(owner, space, operation, "credential-broker", operatorKey)
	if err != nil {
		return nil, fmt.Errorf("broker operator token: %w", err)
	}
	return &cv1.Client{T: cv1.HTTP{C: httpapi.NewClient(brokerURL, token)}}, nil
}

func setSkillCredential(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: hubctl secret set-skill <owner> <space> <name>")
	}
	value, err := io.ReadAll(io.LimitReader(in, 8193))
	if err != nil || len(value) > 8192 {
		return fmt.Errorf("read skill credential input")
	}
	c, err := skillCredentialClient(args[0], args[1], "SetSkillCredential")
	if err != nil {
		return err
	}
	res, err := cv1.SetSkillCredential(ctx, c, cv1.SetSkillCredentialReq{
		Owner: args[0], Space: args[1], Name: args[2], Value: strings.TrimRight(string(value), "\r\n"),
	})
	if err != nil {
		return fmt.Errorf("store skill credential: %w", err)
	}
	if _, err := fmt.Fprintf(out, "%s version %d\n", res.Ref, res.Version); err != nil {
		return fmt.Errorf("write skill connection reference: %w", err)
	}
	return nil
}

func bindSkill(ctx context.Context, args []string) error {
	if len(args) != 7 {
		return fmt.Errorf("usage: hubctl secret bind-skill <owner> <space> <skill> <revision> <script> <slot> <ref|->")
	}
	ref := args[6]
	if ref == "-" {
		ref = ""
	}
	c, err := skillCredentialClient(args[0], args[1], "BindSkill")
	if err != nil {
		return err
	}
	if err := cv1.BindSkill(ctx, c, cv1.BindSkillReq{Owner: args[0], Space: args[1], Ref: ref,
		Binding: cv1.SkillBinding{Name: args[2], Revision: args[3], Script: args[4], Slot: args[5]}}); err != nil {
		return fmt.Errorf("bind skill reference: %w", err)
	}
	return nil
}
