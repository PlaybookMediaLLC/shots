use anlg_api_auth::{AuthContext, CreditAction, ShotsAuth, ShotsSession};
use anlg_session_auth::server::Error as SessionAuthError;
use axum::{
    Json,
    extract::{Request, State},
    http::{HeaderMap, Method, StatusCode},
    middleware::Next,
    response::{IntoResponse, Response},
};
use serde_json::json;
use uuid::Uuid;

#[derive(Clone)]
pub struct CreditMeterState {
    pub shots: ShotsAuth,
    pub action: CreditAction,
    pub credits: u32,
}

impl CreditMeterState {
    pub fn new(shots: ShotsAuth, action: CreditAction, credits: u32) -> Self {
        Self {
            shots,
            action,
            credits,
        }
    }
}

fn is_billable_request(action: CreditAction, method: &Method, path: &str) -> bool {
    match action {
        CreditAction::Llm => *method == Method::POST,
        CreditAction::Stt => {
            if *method == Method::GET && path.starts_with("/stt/status/") {
                return false;
            }
            if path.starts_with("/stt/callback/") {
                return false;
            }
            *method == Method::GET || *method == Method::POST
        }
        CreditAction::Research => *method == Method::POST,
        CreditAction::Diarization => {
            *method == Method::POST
                && (path.ends_with("/diarize")
                    || path.ends_with("/identify")
                    || path.ends_with("/voiceprint"))
        }
    }
}

fn is_workspace_paid(ws: &anlg_api_auth::ShotsWorkspace) -> bool {
    ws.features.get("founder_hub:pro") == Some(&true)
        || ws.features.get("workspace:paid") == Some(&true)
}

fn resolve_paid_workspace(
    session: &ShotsSession,
    headers: &HeaderMap,
    require_paid: bool,
) -> Result<Option<Uuid>, Response> {
    let mut requested_header: Option<Uuid> = None;
    for raw in headers.get_all("x-shots-organization-id") {
        let Ok(text) = raw.to_str() else {
            return Err((
                StatusCode::BAD_REQUEST,
                [("cache-control", "no-store")],
                Json(json!({ "error": "invalid_shots_workspace" })),
            )
                .into_response());
        };
        let trimmed = text.trim();
        if trimmed.is_empty() {
            continue;
        }
        let Ok(parsed) = Uuid::parse_str(trimmed) else {
            return Err((
                StatusCode::BAD_REQUEST,
                [("cache-control", "no-store")],
                Json(json!({ "error": "invalid_shots_workspace" })),
            )
                .into_response());
        };
        if let Some(prev) = requested_header
            && prev != parsed
        {
            return Err((
                StatusCode::BAD_REQUEST,
                [("cache-control", "no-store")],
                Json(json!({ "error": "invalid_shots_workspace" })),
            )
                .into_response());
        }
        requested_header = Some(parsed);
    }

    if let Some(requested) = requested_header {
        let member = session.workspaces.iter().find(|ws| {
            ws.workspace_id == requested && ws.permissions.iter().any(|p| p == "workspace:read")
        });
        let Some(ws) = member else {
            return Err((
                StatusCode::FORBIDDEN,
                [("cache-control", "no-store")],
                Json(json!({ "error": "workspace_not_authorized" })),
            )
                .into_response());
        };
        let paid = is_workspace_paid(ws);
        if !paid && require_paid {
            return Err((
                StatusCode::PAYMENT_REQUIRED,
                [("cache-control", "no-store")],
                Json(json!({
                    "error": "subscription_required",
                    "message": "The selected Shots workspace does not include hosted Founder Hub AI credits."
                })),
            )
                .into_response());
        }
        return Ok(paid.then_some(ws.workspace_id));
    }

    let resolved = session
        .workspaces
        .iter()
        .find(|ws| ws.permissions.iter().any(|p| p == "workspace:read") && is_workspace_paid(ws))
        .map(|ws| ws.workspace_id);
    if resolved.is_none() && require_paid {
        return Err((
            StatusCode::PAYMENT_REQUIRED,
            [("cache-control", "no-store")],
            Json(json!({
                "error": "subscription_required",
                "message": "A paid Shots workspace is required for this AI action."
            })),
        )
            .into_response());
    }
    Ok(resolved)
}

/// Axum middleware that debits Shots workspace AI credits before executing
/// hosted LLM, STT, Research, or Pyannote diarization handlers.
pub async fn meter_credits(
    State(state): State<CreditMeterState>,
    request: Request,
    next: Next,
) -> Result<Response, Response> {
    if !is_billable_request(state.action, request.method(), request.uri().path()) {
        return Ok(next.run(request).await);
    }

    let Some(auth) = request.extensions().get::<AuthContext>() else {
        return Err((
            StatusCode::UNAUTHORIZED,
            [("cache-control", "no-store")],
            Json(json!({ "error": "unauthorized" })),
        )
            .into_response());
    };
    let Some(session) = auth.shots.as_ref() else {
        return Err((
            StatusCode::UNAUTHORIZED,
            [("cache-control", "no-store")],
            Json(json!({ "error": "unauthorized" })),
        )
            .into_response());
    };

    let require_paid = auth.claims.is_paid()
        || matches!(
            state.action,
            CreditAction::Research | CreditAction::Diarization
        );
    let Some(workspace_id) = resolve_paid_workspace(session, request.headers(), require_paid)?
    else {
        // Unpaid caller on a free-tier-eligible route (governed by free-tier rate limits).
        return Ok(next.run(request).await);
    };

    match state
        .shots
        .consume_credits(&auth.token, workspace_id, state.credits, state.action)
        .await
    {
        Ok(true) => Ok(next.run(request).await),
        Ok(false) => Err((
            StatusCode::PAYMENT_REQUIRED,
            [("cache-control", "no-store")],
            Json(json!({
                "error": "credits_exhausted",
                "message": "Your Shots workspace has reached its monthly AI credit allowance."
            })),
        )
            .into_response()),
        Err(SessionAuthError::InvalidToken) => Err((
            StatusCode::UNAUTHORIZED,
            [("cache-control", "no-store")],
            Json(json!({ "error": "invalid_token" })),
        )
            .into_response()),
        Err(_) => Err((
            StatusCode::SERVICE_UNAVAILABLE,
            [("cache-control", "no-store")],
            Json(json!({ "error": "credit_authority_unavailable" })),
        )
            .into_response()),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use axum::{
        Router,
        body::Body,
        middleware,
        routing::{get, post},
    };
    use tower::ServiceExt;
    use wiremock::{
        Mock, MockServer, ResponseTemplate,
        matchers::{body_json, header, method, path},
    };

    fn test_session(workspace_id: Uuid, paid: bool) -> ShotsSession {
        let owner = serde_json::json!({
            "emailVerified": true,
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {"id": "u1", "email": "founder@example.test", "name": "Founder", "image": null},
            "accountUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
            "role": "owner",
            "permissions": ["workspace:read"]
        });
        serde_json::from_value(serde_json::json!({
            "emailVerified": true,
            "revision": "1",
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {"id": "u1", "email": "founder@example.test", "name": "Founder", "image": null},
            "accountUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
            "sessionId": "sess-1",
            "expiresAt": "2099-01-01T00:00:00Z",
            "workspaces": [{
                "organizationId": "org-1",
                "workspaceId": workspace_id.to_string(),
                "ownerUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
                "owner": owner,
                "members": [owner],
                "name": "Solo",
                "role": "owner",
                "permissions": ["workspace:read"],
                "features": {"founder_hub:pro": paid}
            }]
        }))
        .unwrap()
    }

    fn auth_ctx(workspace_id: Uuid, paid: bool) -> AuthContext {
        let session = test_session(workspace_id, paid);
        AuthContext {
            token: "live-token".to_string(),
            claims: session.claims(),
            shots: Some(session),
        }
    }

    #[tokio::test]
    async fn meters_billable_llm_requests_and_blocks_on_exhaustion() {
        let server = MockServer::start().await;
        let shots =
            ShotsAuth::new(&server.uri(), "test-shots-service-token-thirty-two-bytes").unwrap();
        let workspace_id = Uuid::parse_str("db2ddcf4-8e8e-45a7-b5b2-97b5fa0a0737").unwrap();
        let meter = CreditMeterState::new(shots, CreditAction::Llm, 1);

        let app = Router::new()
            .route("/chat/completions", post(|| async { StatusCode::OK }))
            .route_layer(middleware::from_fn_with_state(meter, meter_credits));

        Mock::given(method("POST"))
            .and(path("/api/founder-hub/credits/consume"))
            .and(header("x-shots-organization-id", workspace_id.to_string()))
            .and(body_json(json!({ "credits": 1, "action": "llm" })))
            .respond_with(
                ResponseTemplate::new(200)
                    .set_body_json(json!({ "consumed": 1, "remaining": 299 })),
            )
            .mount(&server)
            .await;

        let mut req = Request::builder()
            .method(Method::POST)
            .uri("/chat/completions")
            .body(Body::empty())
            .unwrap();
        req.extensions_mut().insert(auth_ctx(workspace_id, true));
        let res = app.clone().oneshot(req).await.unwrap();
        assert_eq!(res.status(), StatusCode::OK);

        server.reset().await;
        Mock::given(method("POST"))
            .and(path("/api/founder-hub/credits/consume"))
            .respond_with(ResponseTemplate::new(429))
            .mount(&server)
            .await;
        let mut req = Request::builder()
            .method(Method::POST)
            .uri("/chat/completions")
            .body(Body::empty())
            .unwrap();
        req.extensions_mut().insert(auth_ctx(workspace_id, true));
        let res = app.oneshot(req).await.unwrap();
        assert_eq!(res.status(), StatusCode::PAYMENT_REQUIRED);
    }

    #[tokio::test]
    async fn skips_status_polls_without_calling_shots() {
        let server = MockServer::start().await;
        let shots =
            ShotsAuth::new(&server.uri(), "test-shots-service-token-thirty-two-bytes").unwrap();
        let workspace_id = Uuid::parse_str("db2ddcf4-8e8e-45a7-b5b2-97b5fa0a0737").unwrap();
        let meter = CreditMeterState::new(shots, CreditAction::Stt, 1);

        let app = Router::new()
            .route("/stt/status/{id}", get(|| async { StatusCode::OK }))
            .route_layer(middleware::from_fn_with_state(meter, meter_credits));

        let mut req = Request::builder()
            .method(Method::GET)
            .uri("/stt/status/job-123")
            .body(Body::empty())
            .unwrap();
        req.extensions_mut().insert(auth_ctx(workspace_id, true));
        let res = app.oneshot(req).await.unwrap();
        assert_eq!(res.status(), StatusCode::OK);
        assert!(server.received_requests().await.unwrap().is_empty());
    }

    #[test]
    fn resolve_paid_workspace_blocks_free_workspace_bypass_when_paid_required() {
        let free_ws = Uuid::new_v4();
        let paid_ws = Uuid::new_v4();
        let owner = json!({
            "emailVerified": true,
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {"id": "u1", "email": "founder@example.test", "name": "Founder", "image": null},
            "accountUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
            "role": "owner",
            "permissions": ["workspace:read"]
        });
        let session: ShotsSession = serde_json::from_value(json!({
            "emailVerified": true,
            "revision": "1",
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {"id": "u1", "email": "founder@example.test", "name": "Founder", "image": null},
            "accountUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
            "sessionId": "sess-1",
            "expiresAt": "2099-01-01T00:00:00Z",
            "workspaces": [
                {
                    "organizationId": "org-free",
                    "workspaceId": free_ws.to_string(),
                    "ownerUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
                    "owner": owner,
                    "members": [owner],
                    "name": "Free Sandbox",
                    "role": "owner",
                    "permissions": ["workspace:read"],
                    "features": {"founder_hub:pro": false}
                },
                {
                    "organizationId": "org-paid",
                    "workspaceId": paid_ws.to_string(),
                    "ownerUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
                    "owner": owner,
                    "members": [owner],
                    "name": "Paid Workspace",
                    "role": "owner",
                    "permissions": ["workspace:read"],
                    "features": {"founder_hub:pro": true}
                }
            ]
        }))
        .unwrap();

        let mut headers = HeaderMap::new();
        headers.insert(
            "x-shots-organization-id",
            free_ws.to_string().parse().unwrap(),
        );
        // Paid user attempting to select free workspace must be rejected with 402.
        let err = resolve_paid_workspace(&session, &headers, true).unwrap_err();
        assert_eq!(err.status(), StatusCode::PAYMENT_REQUIRED);

        // Selecting the paid workspace succeeds.
        headers.insert(
            "x-shots-organization-id",
            paid_ws.to_string().parse().unwrap(),
        );
        assert_eq!(
            resolve_paid_workspace(&session, &headers, true).unwrap(),
            Some(paid_ws)
        );
    }
}
