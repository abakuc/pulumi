package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/abakuc/pulumi/provider/internal/client"
	"github.com/abakuc/pulumi/provider/internal/operationkey"
	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
	"github.com/pulumi/pulumi-go-provider/middleware/schema"
	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

type Config struct {
	OrganisationID      string `pulumi:"organisationId"`
	DeploymentNamespace string `pulumi:"deploymentNamespace"`
	AccessToken         string `pulumi:"accessToken,optional" provider:"secret"`
	APIOrigin           string `pulumi:"apiOrigin,optional"`
	AllowLoopback       bool   `pulumi:"allowLoopback,optional"`
	api                 *client.Client
}

func (c *Config) Annotate(a infer.Annotator) {
	a.SetDefault(&c.APIOrigin, client.Origin)
}
func (c *Config) Configure(ctx context.Context) error {
	c.api = nil
	if !client.ValidOrganisation(c.OrganisationID) || c.DeploymentNamespace == "" || !utf8.ValidString(c.DeploymentNamespace) {
		return errors.New("valid organisationId and stable deploymentNamespace are required")
	}
	// A preview without credentials is permitted; any remote call still fails closed.
	// Validate endpoint even when preview has no access credential.
	token := c.AccessToken
	if token == "" {
		token = os.Getenv("ABAKUC_ACCESS_TOKEN")
	}
	if token == "" {
		_, err := client.New(c.OrganisationID, "preview-validation-only", c.APIOrigin, c.AllowLoopback)
		return err
	}
	var err error
	c.api, err = client.New(c.OrganisationID, token, c.APIOrigin, c.AllowLoopback)
	return err
}
func api(ctx context.Context) (*client.Client, error) {
	c := infer.GetConfig[*Config](ctx)
	if c.api == nil {
		return nil, errors.New("an existing Abakuc access token is required")
	}
	return c.api, nil
}

type Args struct {
	OrganisationID     string `pulumi:"organisationId"`
	Name               string `pulumi:"name"`
	DeletionProtection bool   `pulumi:"deletionProtection,optional"`
}
type State struct {
	Args
	ResourceVersion string `pulumi:"resourceVersion"`
	Phase           string `pulumi:"phase"`
}
type Project struct{}

func (*Project) Annotate(a infer.Annotator) { a.SetToken("core", "Project") }
func state(p client.Project) State {
	return State{Args: Args{p.OrganisationID, p.Name, p.DeletionProtection}, ResourceVersion: p.ResourceVersion, Phase: p.Phase}
}
func check(ctx context.Context, a Args) error {
	if a.OrganisationID != infer.GetConfig[*Config](ctx).OrganisationID {
		return errors.New("resource and provider organisation must match")
	}
	if !utf8.ValidString(a.Name) || utf8.RuneCountInString(a.Name) < 1 || utf8.RuneCountInString(a.Name) > 80 || strings.TrimSpace(a.Name) != a.Name {
		return errors.New("name must contain 1 to 80 Unicode characters with no surrounding whitespace")
	}
	for _, r := range a.Name {
		if r < 32 || r == 127 {
			return errors.New("name cannot contain control characters")
		}
	}
	return nil
}

type urnKey struct{}

func (*Project) Check(ctx context.Context, r infer.CheckRequest) (infer.CheckResponse[Args], error) {
	inputs, failures, err := infer.DefaultCheck[Args](ctx, r.NewInputs)
	result := infer.CheckResponse[Args]{Inputs: inputs, Failures: failures}
	if err != nil || len(failures) > 0 {
		return result, err
	}
	if !r.NewInputs.Get("organisationId").IsComputed() && inputs.OrganisationID != infer.GetConfig[*Config](ctx).OrganisationID {
		result.Failures = append(result.Failures, p.CheckFailure{Property: "organisationId", Reason: "resource and provider organisation must match"})
	}
	if !r.NewInputs.Get("name").IsComputed() {
		in := inputs
		in.OrganisationID = infer.GetConfig[*Config](ctx).OrganisationID
		if err := check(ctx, in); err != nil {
			result.Failures = append(result.Failures, p.CheckFailure{Property: "name", Reason: err.Error()})
		}
	}
	return result, nil
}

func (*Project) Create(ctx context.Context, r infer.CreateRequest[Args]) (infer.CreateResponse[State], error) {
	result := infer.CreateResponse[State]{Output: State{Args: r.Inputs}}
	if r.DryRun {
		return result, nil
	}
	if err := check(ctx, r.Inputs); err != nil {
		return result, err
	}
	c, err := api(ctx)
	if err != nil {
		return result, err
	}
	urn, _ := ctx.Value(urnKey{}).(string)
	key, err := operationkey.Create(infer.GetConfig[*Config](ctx).DeploymentNamespace, r.Inputs.OrganisationID, urn)
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for range 100 {
		resolved, err := c.Resolve(ctx, key)
		if err != nil {
			return result, err
		}
		switch resolved.State {
		case "deleted":
			if seen[resolved.ID] {
				return result, errors.New("create resolution cycle")
			}
			seen[resolved.ID] = true
			key, err = operationkey.Next(key, resolved.ID)
			if err != nil {
				return result, err
			}
			continue
		case "ready":
			result.ID = resolved.Resource.ID
			result.Output = state(*resolved.Resource)
		case "absent":
			created, err := c.Create(ctx, r.Inputs.Name, r.Inputs.DeletionProtection, key)
			if err != nil {
				return result, err
			}
			result.ID = created.ID
			result.Output = state(created)
		}
		if result.Output.Args != r.Inputs {
			return result, infer.ResourceInitFailedError{Reasons: []string{"Recovered Project differs from desired configuration; refresh and review before updating"}}
		}
		return result, nil
	}
	return result, errors.New("create incarnation recovery limit reached")
}
func (*Project) Diff(ctx context.Context, r infer.DiffRequest[Args, State]) (infer.DiffResponse, error) {
	diffs := map[string]p.PropertyDiff{}
	if r.State.OrganisationID != r.Inputs.OrganisationID {
		diffs["organisationId"] = p.PropertyDiff{Kind: p.UpdateReplace}
	}
	if r.State.Name != r.Inputs.Name {
		diffs["name"] = p.PropertyDiff{Kind: p.Update}
	}
	if r.State.DeletionProtection != r.Inputs.DeletionProtection {
		diffs["deletionProtection"] = p.PropertyDiff{Kind: p.Update}
	}
	return infer.DiffResponse{HasChanges: len(diffs) > 0, DetailedDiff: diffs}, nil
}
func (*Project) Read(ctx context.Context, r infer.ReadRequest[Args, State]) (infer.ReadResponse[Args, State], error) {
	var result infer.ReadResponse[Args, State]
	if r.State.OrganisationID != "" && r.State.OrganisationID != infer.GetConfig[*Config](ctx).OrganisationID {
		return result, errors.New("resource and provider organisation must match")
	}
	c, err := api(ctx)
	if err != nil {
		return result, err
	}
	remote, err := c.Get(ctx, r.ID)
	if client.Missing(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.ID = remote.ID
	result.State = state(remote)
	result.Inputs = result.State.Args
	return result, nil
}
func mutationKey(op, id, revision string, args Args) string {
	data, _ := json.Marshal([]any{"abakuc.pulumi.mutation.v1", op, args.OrganisationID, id, revision, args.Name, args.DeletionProtection})
	sum := sha256.Sum256(data)
	return "pulumi-v1-" + hex.EncodeToString(sum[:])
}
func (*Project) Update(ctx context.Context, r infer.UpdateRequest[Args, State]) (infer.UpdateResponse[State], error) {
	result := infer.UpdateResponse[State]{Output: r.State}
	if r.DryRun {
		result.Output.Args = r.Inputs
		return result, nil
	}
	if err := check(ctx, r.Inputs); err != nil {
		return result, err
	}
	if r.Inputs.OrganisationID != r.State.OrganisationID {
		return result, errors.New("organisation is immutable")
	}
	c, err := api(ctx)
	if err != nil {
		return result, err
	}
	remote, err := c.Update(ctx, r.ID, r.State.ResourceVersion, r.Inputs.Name, r.Inputs.DeletionProtection, mutationKey("update", r.ID, r.State.ResourceVersion, r.Inputs))
	if err != nil {
		return result, err
	}
	result.Output = state(remote)
	return result, nil
}
func (*Project) Delete(ctx context.Context, r infer.DeleteRequest[State]) (infer.DeleteResponse, error) {
	result := infer.DeleteResponse{}
	if r.State.OrganisationID != infer.GetConfig[*Config](ctx).OrganisationID {
		return result, errors.New("resource and provider organisation must match")
	}
	c, err := api(ctx)
	if err != nil {
		return result, err
	}
	// The read confirms authorised absence only; never adopt its newer revision.
	_, err = c.Get(ctx, r.ID)
	if client.Missing(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	return result, c.Delete(ctx, r.ID, r.State.ResourceVersion, mutationKey("delete", r.ID, r.State.ResourceVersion, Args{OrganisationID: r.State.OrganisationID}))
}

func New() p.Provider {
	provider := infer.Provider(infer.Options{Metadata: schema.Metadata{License: "MIT", DisplayName: "Abakuc", Publisher: "Abakuc", Homepage: "https://abakuc.com", Description: "Experimental native Abakuc provider; not release qualified", Repository: "https://github.com/abakuc/pulumi", PluginDownloadURL: "github://api.github.com/abakuc/pulumi", LanguageMap: map[string]any{
		"go":     map[string]any{"importBasePath": "github.com/abakuc/pulumi/sdk/go/abakuc", "respectSchemaVersion": true},
		"nodejs": map[string]any{"packageName": "@abakuc/pulumi", "respectSchemaVersion": true},
		"python": map[string]any{"packageName": "pulumi_abakuc", "respectSchemaVersion": true},
		"csharp": map[string]any{"rootNamespace": "Abakuc", "namespaces": map[string]string{"abakuc": "Pulumi"}, "packageReferences": map[string]string{"Pulumi": "3.*"}, "respectSchemaVersion": true},
		"java":   map[string]any{"basePackage": "com.abakuc"},
	}}, Config: infer.Config(&Config{}), Resources: []infer.InferredResource{infer.Resource[*Project, Args, State](&Project{})}})
	getSchema := provider.GetSchema
	provider.GetSchema = func(ctx context.Context, r p.GetSchemaRequest) (p.GetSchemaResponse, error) {
		response, err := getSchema(ctx, r)
		if err != nil {
			return response, err
		}
		var spec pschema.PackageSpec
		if err = json.Unmarshal([]byte(response.Schema), &spec); err != nil {
			return p.GetSchemaResponse{}, errors.New("invalid inferred schema")
		}
		delete(spec.Config.Variables, "accessToken")
		data, err := json.Marshal(spec)
		response.Schema = string(data)
		return response, err
	}
	create := provider.Create
	provider.Create = func(ctx context.Context, r p.CreateRequest) (p.CreateResponse, error) {
		return create(context.WithValue(ctx, urnKey{}, string(r.Urn)), r)
	}
	// infer's default replaces the provider for every configuration change. Token
	// renewal and namespace changes must not cascade into resource replacement.
	provider.DiffConfig = func(ctx context.Context, r p.DiffRequest) (p.DiffResponse, error) {
		diffs := map[string]p.PropertyDiff{}
		for _, field := range []string{"organisationId", "deploymentNamespace", "accessToken", "apiOrigin", "allowLoopback", "version"} {
			if !r.State.Get(field).Equals(r.Inputs.Get(field)) {
				kind := p.Update
				if field == "organisationId" || field == "apiOrigin" {
					kind = p.UpdateReplace
				}
				diffs[field] = p.PropertyDiff{Kind: kind, InputDiff: true}
			}
		}
		return p.DiffResponse{HasChanges: len(diffs) > 0, DetailedDiff: diffs}, nil
	}
	return provider
}
