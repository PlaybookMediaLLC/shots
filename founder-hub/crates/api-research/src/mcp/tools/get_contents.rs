use rmcp::{ErrorData as McpError, model::*};

use crate::state::AppState;

pub(crate) async fn get_contents(
    state: &AppState,
    mut params: anlg_exa::GetContentsRequest,
) -> Result<CallToolResult, McpError> {
    params.urls.truncate(10);
    if let Some(ids) = params.ids.as_mut() {
        ids.truncate(10);
    }
    if let Some(subpages) = params.subpages.as_mut() {
        *subpages = (*subpages).min(5);
    }
    if let Some(timeout) = params.livecrawl_timeout.as_mut() {
        *timeout = (*timeout).clamp(1_000, 30_000);
    }
    let response = state
        .exa
        .get_contents(params)
        .await
        .map_err(|e: anlg_exa::Error| McpError::internal_error(e.to_string(), None))?;

    Ok(CallToolResult::success(vec![ContentBlock::text(
        serde_json::to_string(&response)
            .map_err(|e| McpError::internal_error(e.to_string(), None))?,
    )]))
}
