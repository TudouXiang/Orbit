package orbit

import (
	"regexp"
	"slices"
	"strings"
)

// The dashboard and API use the same list of capabilities. A web launcher is
// deliberately distinct from an API integration. No guessed credentials, no
// pre-authorized actions, no scanning default ports.
type appType struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Group  string `json:"group"`
	Port   int    `json:"port"`
	Mark   string `json:"mark"`
	Help   string `json:"help"`
	Docs   string `json:"docs"`
	Read   string `json:"read"`
	Auth   string `json:"auth"`
	Param  string `json:"param"`
	Action string `json:"action"`
}

// Built-in plugins own their metadata, parameter policy and protocol hooks.
// The registry is assembled by init functions, then immutable. Enabled flags,
// local manifests and network credentials always live on a specific Server.
type appPlugin struct {
	appType
	local       *toolSpec
	inputs      pluginInputs
	order       int
	recommended bool
	native      bool
	sensitive   bool
	jsonReply   bool
	validate    func(string) bool
	build       func(param, text string) (pluginRequest, error)
	summarize   func(*appReport, []byte)
}

// The same input contract drives the web form and the request builder.
type pluginInputs struct {
	Path       string `json:"path,omitempty"`
	HTTPS      bool   `json:"https,omitempty"`
	Required   bool   `json:"required,omitempty"`
	Body       string `json:"body,omitempty"`
	AllowBasic bool   `json:"allowBasic,omitempty"`
	Example    string `json:"example,omitempty"`
}
type pluginRequest struct {
	path    string
	payload any // GET when nil; otherwise a JSON POST
}

var (
	builtInKey     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,55}$`)
	builtinPlugins = make(map[string]appPlugin)
	pluginOrder    []string
	appTypes       = make(map[string]appType)
	catalog        []appType
)

func registerPlugin(p appPlugin) {
	if _, duplicate := builtinPlugins[p.ID]; duplicate || !builtInKey.MatchString(p.ID) || strings.HasPrefix(p.ID, "web-") ||
		!validPort(p.Port) || strings.TrimSpace(p.Name) == "" || p.Group == "" || p.Mark == "" ||
		!slices.Contains([]string{"", "key", "raw", "bearer", "basic"}, p.Auth) ||
		(p.Action != "") != (p.build != nil) || (p.Read != "") != (p.summarize != nil) || (p.Param != "") != (p.validate != nil) {
		panic("invalid or duplicate Orbit plugin: " + p.ID)
	}
	for _, prior := range builtinPlugins {
		if strings.EqualFold(prior.Name, p.Name) {
			panic("duplicate display name: " + p.ID)
		}
	}
	if p.validate != nil {
		p.inputs.Required = !p.validate("")
	}
	if p.inputs.Body != "" && (p.build == nil || (p.inputs.Body != "text" && p.inputs.Body != "url")) || p.inputs.AllowBasic && p.Auth != "bearer" {
		panic("inconsistent input declaration: " + p.ID)
	}
	if spec := p.local; spec != nil {
		if (spec.accounts != nil) != (spec.accountKind != "") || (spec.accountKind != "" && spec.accountKind != "files" && spec.accountKind != "topics") ||
			(spec.binary == "" && (spec.args != nil || spec.env != nil || spec.seed != nil || spec.accounts != nil)) {
			panic("inconsistent runtime capabilities: " + p.ID)
		}
		if spec.rank == 0 {
			spec.rank = p.order
		}

		if !validPort(spec.port) || spec.hint == "" || spec.rank < 1 || strings.ContainsAny(spec.binary+spec.helper, "/\\:") {
			panic("invalid runtime template: " + p.ID)
		}
		spec.id = p.ID
		p.inputs.Path = spec.basePath
		at := 0
		for at < len(launchTools) && (launchTools[at].rank < spec.rank || launchTools[at].rank == spec.rank && launchTools[at].id < p.ID) {
			at++
		}
		launchTools = slices.Insert(launchTools, at, *spec)
	}
	builtinPlugins[p.ID] = p
	index, appIndex := 0, 0
	for index < len(pluginOrder) {
		prior := builtinPlugins[pluginOrder[index]]
		if prior.order > p.order || prior.order == p.order && prior.ID > p.ID {
			break
		}
		if !prior.native {
			appIndex++
		}
		index++
	}
	pluginOrder = slices.Insert(pluginOrder, index, p.ID)
	if !p.native {
		appTypes[p.ID] = p.appType
		catalog = slices.Insert(catalog, appIndex, p.appType)
	}
}

func validTopic(param string) bool    { return appTopicRE.MatchString(param) }
func validActionID(param string) bool { return param == "" || appParamRE.MatchString(param) }
