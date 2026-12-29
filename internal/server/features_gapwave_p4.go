package server

// Features of gap-wave package P4 (2026-12-13; docs/protocol/agents.md
// §2, turns.md, workflows.md, storage.md):
//   - agent_result_totals: the Agent result data carries resolved_model,
//     total_tokens, total_tool_use_count, total_duration_ms, tools_used
//     and tool_stats;
//   - agent_turn_limit: a child stopped at its maxTurns says so in its
//     result (data turn_limit, Claude Code's note);
//   - agent_roster: a child is told the named agents running beside it;
//   - agent_stall_watchdog: CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS;
//   - tool_call_skipped: the calls after an answered AskUserQuestion do
//     not run (tool_result data skipped);
//   - media_strip_retry: a picture or document the API refuses is
//     removed and the call made again (api_error media_removed);
//   - workflow_resume_ended: workflow.resume also takes a failed or a
//     stopped run;
//   - job_state_classifier: jobs/<short>/state.json has Claude Code's
//     states and a model-written detail for background sessions;
//   - project_dir_name: CLAUDE_CODE_PROJECT_DIR_NAME names a session's
//     project folder;
//   - monitor_ends_with_caller: a child's active monitor keeps its run
//     open, and a synchronous child's monitor ends with its final
//     response (Monitor result data ends_with_final_response).
//   - subagent_output_file: subagent.started names the child's
//     transcript file (output_file), when the daemon keeps one.
func init() {
	RegisterFeatures("agent_result_totals", "agent_turn_limit", "agent_roster", "agent_stall_watchdog",
		"tool_call_skipped", "media_strip_retry", "workflow_resume_ended", "job_state_classifier", "project_dir_name",
		"monitor_ends_with_caller", "subagent_output_file")
}
