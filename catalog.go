package main

import (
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
	order       int
	recommended bool
	native      bool
	sensitive   bool
	jsonReply   bool
	validate    func(string) bool
	build       func(param, text string) (pluginRequest, error)
	summarize   func(*appReport, []byte)
}

type pluginRequest struct {
	path    string
	payload any // GET when nil; otherwise a JSON POST
}

var (
	builtinPlugins = make(map[string]appPlugin)
	pluginOrder    []string
	appTypes       = make(map[string]appType)
	catalog        []appType
)

func registerPlugin(p appPlugin) {
	if _, duplicate := builtinPlugins[p.ID]; duplicate || p.ID == "" || strings.HasPrefix(p.ID, "web-") ||
		(p.Action != "") != (p.build != nil) || (p.Read != "") != (p.summarize != nil) || (p.Param != "") != (p.validate != nil) {
		panic("invalid or duplicate Orbit plugin: " + p.ID)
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
