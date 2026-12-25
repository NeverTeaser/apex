package docs

import "embed"

// ScalarStandaloneJSGz holds the gzipped Scalar API Reference standalone bundle served at /rpc/v1/docs/scalar.js.
//
//go:embed scalar-standalone.js.gz
var ScalarStandaloneJSGz []byte

// AgentSpecMD holds the embedded custom agent runtime specification markdown.
//
//go:embed AGENT_SPEC.md
var AgentSpecMD string

// AgentSkillFS holds the embedded Agent integration skill bundle served from developer docs.
//
//go:embed all:skill
var AgentSkillFS embed.FS
