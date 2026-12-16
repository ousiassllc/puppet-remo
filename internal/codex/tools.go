package codex

import (
	"github.com/ousiassllc/puppet-remo/internal/codex/protocol"
	"github.com/ousiassllc/puppet-remo/internal/domain"
	"github.com/ousiassllc/puppet-remo/internal/openai"
)

// DesktopToolSpec は thread/start の dynamicTools に渡す namespace desktop（openai.DesktopTools をそのまま関数にしたもの）。
func DesktopToolSpec() protocol.DynamicToolSpec { return DesktopToolSpecFor("") }

// DesktopToolSpecFor は mode の namespace desktop。mode が空なら DesktopToolSpec と同じ（通常のタスク）。
// ライブ操作（#313）は openai.LiveTools(mode)（act は annotate・confirm_with_owner つき、guide は screenshot・wait・annotate だけ）。
func DesktopToolSpecFor(mode domain.LiveMode) protocol.DynamicToolSpec {
	tools := openai.DesktopTools
	if mode != "" {
		tools = openai.LiveTools(mode)
	}
	spec := protocol.DynamicToolSpec{
		Type: protocol.ToolTypeNamespace, Name: openai.DesktopNamespace, Description: openai.NamespaceDescriptionFor(mode),
		Tools: make([]protocol.DynamicToolFunction, 0, len(tools)),
	}
	for _, t := range tools {
		spec.Tools = append(spec.Tools, protocol.DynamicToolFunction{
			Type: protocol.ToolTypeFunction, Name: t.Name, Description: t.Description, InputSchema: t.Parameters,
		})
	}
	return spec
}
