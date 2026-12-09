use anlg_api_auth::{AuthContext, OAuthTokenError};
use axum::{
    extract::{Request, State},
    http::{HeaderMap, Uri, header},
    middleware::Next,
    response::Response,
};
use sha2::{Digest, Sha256};
use uuid::Uuid;

use crate::{CloudApiError, state::AppState};

/// Effective workspace boundary for a Cloud API or Cloud MCP request.
/// When pinned by a workspace-scoped API key, callers cannot widen or cross
/// into a different workspace via headers or query parameters.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct CloudApiScope {
    pub workspace_id: Option<Uuid>,
}

fn requested_workspace_id(headers: &HeaderMap, uri: &Uri) -> Result<Option<Uuid>, CloudApiError> {
    let mut parsed_header: Option<Uuid> = None;
    for raw in headers.get_all("x-shots-organization-id") {
        let text = raw
            .to_str()
            .map_err(|_| CloudApiError::InvalidRequest("invalid x-shots-organization-id".into()))?
            .trim();
        if text.is_empty() {
            continue;
        }
        let id = Uuid::parse_str(text)
            .map_err(|_| CloudApiError::InvalidRequest("invalid x-shots-organization-id".into()))?;
        if let Some(prev) = parsed_header
            && prev != id
        {
            return Err(CloudApiError::InvalidRequest(
                "conflicting x-shots-organization-id headers".into(),
            ));
        }
        parsed_header = Some(id);
    }

    let mut parsed_query: Option<Uuid> = None;
    if let Some(query) = uri.query() {
        for (k, v) in url::form_urlencoded::parse(query.as_bytes()) {
            if k != "workspace_id" {
                continue;
            }
            let text = v.trim();
            if text.is_empty() {
                continue;
            }
            let id = Uuid::parse_str(text)
                .map_err(|_| CloudApiError::InvalidRequest("invalid workspace_id".into()))?;
            if let Some(prev) = parsed_query
                && prev != id
            {
                return Err(CloudApiError::InvalidRequest(
                    "conflicting workspace_id query parameters".into(),
                ));
            }
            parsed_query = Some(id);
        }
    }

    match (parsed_header, parsed_query) {
        (Some(h), Some(q)) if h != q => Err(CloudApiError::InvalidRequest(
            "conflicting x-shots-organization-id header and workspace_id query parameter".into(),
        )),
        (Some(h), _) => Ok(Some(h)),
        (None, Some(q)) => Ok(Some(q)),
        (None, None) => Ok(None),
    }
}

pub(crate) fn resolve_scope(
    auth: &AuthContext,
    pinned_workspace_id: Option<Uuid>,
    requested_workspace_id: Option<Uuid>,
) -> Result<CloudApiScope, CloudApiError> {
    let effective = match (pinned_workspace_id, requested_workspace_id) {
        (Some(pinned), Some(requested)) if pinned != requested => {
            return Err(CloudApiError::PermissionDenied);
        }
        (Some(pinned), _) => Some(pinned),
        (None, requested) => requested,
    };
    if let (Some(ws_id), Some(shots)) = (effective, auth.shots.as_ref())
        && !shots.allows(&ws_id.to_string(), "artifact:read")
    {
        return Err(CloudApiError::PermissionDenied);
    }
    Ok(CloudApiScope {
        workspace_id: effective,
    })
}

pub async fn require_cloud_connector_auth(
    State(state): State<AppState>,
    mut request: Request,
    next: Next,
) -> Result<Response, CloudApiError> {
    let token = request
        .headers()
        .get(header::AUTHORIZATION)
        .and_then(|value| value.to_str().ok())
        .and_then(anlg_api_auth::AuthState::extract_token)
        .map(str::trim)
        .filter(|token| !token.is_empty())
        .map(str::to_string)
        .ok_or_else(|| unauthorized(&state, None))?;

    if token.starts_with("anl_") {
        return require_api_key(&state, &token, request, next).await;
    }

    let auth = if request.uri().path().starts_with("/mcp") {
        verify_oauth_token(&state, &token).await?
    } else {
        match state.verify_session_token(&token).await {
            Ok(auth) => auth,
            Err(_) => verify_oauth_token(&state, &token).await?,
        }
    };
    if auth.shots.is_some() {
        if !auth.claims.is_pro() {
            return Err(CloudApiError::SubscriptionRequired);
        }
        if !state
            .get_settings(&auth.claims.sub)
            .await
            .map_err(|e| CloudApiError::Internal(e.to_string()))?
            .enabled
        {
            return Err(CloudApiError::NotEnabled);
        }
    } else {
        enforce_user_status(&state, &auth.claims.sub).await?;
    }
    let requested_ws = requested_workspace_id(request.headers(), request.uri())?;
    let scope = resolve_scope(&auth, None, requested_ws)?;
    request.extensions_mut().insert(auth);
    request.extensions_mut().insert(scope);

    Ok(next.run(request).await)
}

async fn verify_oauth_token(state: &AppState, token: &str) -> Result<AuthContext, CloudApiError> {
    state
        .verify_oauth_token(token)
        .await
        .map_err(|error| match error {
            OAuthTokenError::Invalid => unauthorized(
                state,
                Some(("invalid_token", "Access token is invalid or expired")),
            ),
            OAuthTokenError::InsufficientScope => {
                CloudApiError::InsufficientScope(state.oauth().challenge(Some((
                    "insufficient_scope",
                    "Access token is missing a required scope",
                ))))
            }
        })
}

async fn require_api_key(
    state: &AppState,
    token: &str,
    mut request: Request,
    next: Next,
) -> Result<Response, CloudApiError> {
    if token.len() != 68 {
        return Err(unauthorized(state, None));
    }
    let key_hash = Sha256::digest(token.as_bytes())
        .iter()
        .map(|byte| format!("{byte:02x}"))
        .collect::<String>();
    let requested_ws = requested_workspace_id(request.headers(), request.uri())?;
    let (central, pinned_ws) = if let Some(shots) = state.shots() {
        let binding = state
            .lookup_shots_key(&key_hash)
            .await
            .map_err(|error| CloudApiError::Internal(error.to_string()))?
            .ok_or_else(|| unauthorized(state, None))?;
        let auth = shots
            .key_session(&binding.shots_user_id, &binding.shots_session_id)
            .await
            .map_err(|_| unauthorized(state, None))?;
        if auth.claims.sub != binding.user_id {
            return Err(unauthorized(state, None));
        }
        if !auth.claims.is_pro() {
            return Err(CloudApiError::SubscriptionRequired);
        }
        let pinned_ws = match binding.workspace_id.as_deref() {
            Some(raw) => Some(Uuid::parse_str(raw.trim()).map_err(|_| unauthorized(state, None))?),
            None => None,
        };
        (Some(auth), pinned_ws)
    } else {
        (None, None)
    };
    let verified = state
        .verify_key(&key_hash)
        .await
        .map_err(|error| CloudApiError::Internal(error.to_string()))?
        .ok_or_else(|| unauthorized(state, None))?;

    match verified.status.as_str() {
        "ok" => {}
        "subscription_required" => return Err(CloudApiError::SubscriptionRequired),
        "cloud_api_not_enabled" => return Err(CloudApiError::NotEnabled),
        _ => return Err(unauthorized(state, None)),
    }

    if central
        .as_ref()
        .is_some_and(|auth| auth.claims.sub != verified.user_id)
    {
        return Err(unauthorized(state, None));
    }
    let resolved_auth = central.unwrap_or_else(|| AuthContext {
        shots: None,
        token: String::new(),
        claims: anlg_api_auth::Claims {
            sub: verified.user_id,
            email: None,
            entitlements: vec!["hyprnote_pro".to_string()],
            subscription_status: None,
            trial_end: None,
            has_payment_method: None,
            referral_extension: None,
        },
    });
    let scope = resolve_scope(&resolved_auth, pinned_ws, requested_ws)?;
    request.extensions_mut().insert(resolved_auth);
    request.extensions_mut().insert(scope);

    Ok(next.run(request).await)
}

async fn enforce_user_status(state: &AppState, user_id: &str) -> Result<(), CloudApiError> {
    let verified = state
        .verify_user(user_id)
        .await
        .map_err(|error| CloudApiError::Internal(error.to_string()))?;
    match verified.status.as_str() {
        "ok" => Ok(()),
        "subscription_required" => Err(CloudApiError::SubscriptionRequired),
        "cloud_api_not_enabled" => Err(CloudApiError::NotEnabled),
        _ => Err(unauthorized(state, None)),
    }
}

fn unauthorized(state: &AppState, error: Option<(&str, &str)>) -> CloudApiError {
    CloudApiError::Unauthorized(state.oauth().challenge(error))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn test_auth(workspace_id: Uuid, permissions: Vec<String>) -> AuthContext {
        let user_id = Uuid::new_v4();
        let owner = serde_json::json!({
            "emailVerified": true,
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {
                "id": "shots-user-1",
                "email": "founder@example.test",
                "name": "Founder",
                "image": null
            },
            "accountUserId": user_id,
            "role": "owner",
            "permissions": permissions,
        });
        let session: anlg_api_auth::ShotsSession = serde_json::from_value(serde_json::json!({
            "emailVerified": true,
            "revision": "1",
            "createdAt": "2026-01-01T00:00:00Z",
            "user": owner["user"],
            "accountUserId": user_id,
            "sessionId": "sess-1",
            "expiresAt": (chrono::Utc::now() + chrono::Duration::hours(1)).to_rfc3339(),
            "workspaces": [{
                "organizationId": "org-1",
                "workspaceId": workspace_id,
                "ownerUserId": user_id,
                "name": "Acme",
                "role": "owner",
                "permissions": permissions,
                "features": { "founder_hub:pro": true },
                "owner": owner,
                "members": [owner],
            }]
        }))
        .unwrap();
        AuthContext {
            claims: session.claims(),
            token: String::new(),
            shots: Some(session),
        }
    }

    #[test]
    fn resolve_scope_blocks_cross_workspace_escalation_on_pinned_key() {
        let ws_a = Uuid::new_v4();
        let ws_b = Uuid::new_v4();
        let auth = test_auth(ws_a, vec!["workspace:read".into(), "artifact:read".into()]);
        // Pinned key succeeds for its own workspace or unspecified request.
        assert_eq!(
            resolve_scope(&auth, Some(ws_a), None).unwrap(),
            CloudApiScope {
                workspace_id: Some(ws_a)
            }
        );
        assert_eq!(
            resolve_scope(&auth, Some(ws_a), Some(ws_a)).unwrap(),
            CloudApiScope {
                workspace_id: Some(ws_a)
            }
        );
        // Asking for ws_b with a key pinned to ws_a is forbidden.
        assert!(matches!(
            resolve_scope(&auth, Some(ws_a), Some(ws_b)),
            Err(CloudApiError::PermissionDenied)
        ));
        // Unpinned key asking for unauthorized ws_b is forbidden.
        assert!(matches!(
            resolve_scope(&auth, None, Some(ws_b)),
            Err(CloudApiError::PermissionDenied)
        ));
    }

    #[test]
    fn resolve_scope_requires_artifact_read_permission() {
        let ws_a = Uuid::new_v4();
        let auth = test_auth(ws_a, vec!["workspace:read".into()]);
        assert!(matches!(
            resolve_scope(&auth, Some(ws_a), None),
            Err(CloudApiError::PermissionDenied)
        ));
    }

    #[test]
    fn requested_workspace_id_parses_query_and_rejects_conflicts() {
        let ws_a = Uuid::new_v4();
        let ws_b = Uuid::new_v4();

        let req = axum::http::Request::builder()
            .uri(format!("/v1/meetings?workspace_id={ws_a}"))
            .body(())
            .unwrap();
        let (parts, _) = req.into_parts();
        assert_eq!(
            requested_workspace_id(&parts.headers, &parts.uri).unwrap(),
            Some(ws_a)
        );

        // Conflicting header and query fail with InvalidRequest.
        let req = axum::http::Request::builder()
            .uri(format!("/v1/meetings?workspace_id={ws_a}"))
            .header("x-shots-organization-id", ws_b.to_string())
            .body(())
            .unwrap();
        let (parts, _) = req.into_parts();
        assert!(matches!(
            requested_workspace_id(&parts.headers, &parts.uri),
            Err(CloudApiError::InvalidRequest(_))
        ));

        // Duplicate conflicting headers fail with InvalidRequest.
        let req = axum::http::Request::builder()
            .uri("/v1/meetings")
            .header("x-shots-organization-id", ws_a.to_string())
            .header("x-shots-organization-id", ws_b.to_string())
            .body(())
            .unwrap();
        let (parts, _) = req.into_parts();
        assert!(matches!(
            requested_workspace_id(&parts.headers, &parts.uri),
            Err(CloudApiError::InvalidRequest(_))
        ));

        // Malformed UUID fails with InvalidRequest.
        let req = axum::http::Request::builder()
            .uri("/v1/meetings?workspace_id=not-a-uuid")
            .body(())
            .unwrap();
        let (parts, _) = req.into_parts();
        assert!(matches!(
            requested_workspace_id(&parts.headers, &parts.uri),
            Err(CloudApiError::InvalidRequest(_))
        ));
    }
}
