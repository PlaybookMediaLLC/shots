mod prompts;
mod server;
mod tools;

use crate::state::AppState;

use server::ResearchMcpServer;

fn research_mcp_host() -> String {
    for var in ["FOUNDER_HUB_MCP_URL", "API_BASE_URL"] {
        if let Ok(raw) = std::env::var(var) {
            let trimmed = raw.trim();
            let after_scheme = trimmed
                .split_once("://")
                .map(|(_, rest)| rest)
                .unwrap_or(trimmed);
            let authority = after_scheme.split(['/', '?', '#']).next().unwrap_or("");
            let host = authority
                .rsplit_once('@')
                .map(|(_, hp)| hp)
                .unwrap_or(authority)
                .split(':')
                .next()
                .unwrap_or("");
            if !host.is_empty() {
                return host.to_string();
            }
        }
    }
    "founder-hub-api.shots.playbookmedia.io".to_string()
}

pub(crate) fn mcp_service(
    state: AppState,
) -> rmcp::transport::streamable_http_server::StreamableHttpService<
    ResearchMcpServer,
    rmcp::transport::streamable_http_server::session::local::LocalSessionManager,
> {
    let host = research_mcp_host();
    anlg_mcp::create_stateless_service(move || Ok(ResearchMcpServer::new(state.clone())), &host)
}
