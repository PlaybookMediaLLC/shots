use rmcp::{ErrorData as McpError, model::*};

use crate::state::AppState;

pub(crate) async fn search(
    state: &AppState,
    mut params: anlg_exa::SearchRequest,
) -> Result<CallToolResult, McpError> {
    params.num_results = Some(params.num_results.unwrap_or(10).clamp(1, 20));
    if let Some(additional) = params.additional_queries.as_mut() {
        additional.truncate(5);
    }
    let response = state
        .exa
        .search(params)
        .await
        .map_err(|e: anlg_exa::Error| McpError::internal_error(e.to_string(), None))?;

    Ok(CallToolResult::success(vec![ContentBlock::text(
        serde_json::to_string(&response)
            .map_err(|e| McpError::internal_error(e.to_string(), None))?,
    )]))
}
