use rmcp::{ErrorData as McpError, model::*};

use crate::state::AppState;

pub(crate) async fn read_url(
    state: &AppState,
    mut params: anlg_jina::ReadUrlRequest,
) -> Result<CallToolResult, McpError> {
    if let Some(budget) = params.token_budget.as_mut() {
        *budget = (*budget).clamp(256, 50_000);
    }
    if let Some(timeout) = params.timeout.as_mut() {
        *timeout = (*timeout).clamp(1_000, 30_000);
    }
    let text = state
        .jina
        .read_url(params)
        .await
        .map_err(|e: anlg_jina::Error| McpError::internal_error(e.to_string(), None))?;

    Ok(CallToolResult::success(vec![ContentBlock::text(text)]))
}
