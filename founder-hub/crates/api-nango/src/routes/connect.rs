use anlg_api_auth::AuthContext;
use axum::{Extension, Json, extract::State};
use serde::{Deserialize, Serialize};
use utoipa::ToSchema;

use crate::error::Result;
use crate::state::AppState;

#[derive(Debug, Deserialize, ToSchema)]
pub struct CreateSessionRequest {
    pub integration_id: String,
    #[serde(default = "default_session_mode")]
    pub mode: SessionMode,
    #[serde(default)]
    pub connection_id: Option<String>,
    #[serde(default)]
    #[schema(value_type = Option<String>)]
    pub workspace_id: Option<uuid::Uuid>,
}

fn default_session_mode() -> SessionMode {
    SessionMode::Auto
}

#[derive(Debug, Deserialize, ToSchema)]
#[serde(rename_all = "snake_case")]
pub enum SessionMode {
    Auto,
    Connect,
    Reconnect,
}

#[derive(Debug, Serialize, ToSchema)]
pub struct SessionResponse {
    pub token: String,
    pub expires_at: String,
    pub mode: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub connection_id: Option<String>,
}

#[utoipa::path(
    post,
    path = "/session",
    request_body(content = CreateSessionRequest, content_type = "application/json"),
    responses(
        (status = 200, description = "Session created", body = SessionResponse),
        (status = 401, description = "Unauthorized"),
        (status = 500, description = "Internal server error"),
    ),
    tag = "nango",
)]
pub async fn create_session(
    State(state): State<AppState>,
    Extension(auth): Extension<AuthContext>,
    Json(body): Json<CreateSessionRequest>,
) -> Result<Json<SessionResponse>> {
    let user_id = auth.claims.sub.clone();

    if let Some(workspace_id) = body.workspace_id {
        let allowed = auth.shots.as_ref().is_some_and(|shots| {
            workspace_id != shots.account_user_id
                && shots.workspaces.iter().any(|ws| {
                    ws.workspace_id == workspace_id
                        && ws.permissions.iter().any(|p| p == "workspace:read")
                        && ws.permissions.iter().any(|p| p == "connection:manage")
                })
        });
        if !allowed {
            return Err(crate::error::NangoError::Forbidden(
                "workspace connection:manage permission required".to_string(),
            ));
        }
    }

    match body.mode {
        SessionMode::Connect => {
            // Always create a new connection
        }
        SessionMode::Reconnect => {
            let connection_id = body.connection_id.as_deref().ok_or_else(|| {
                crate::error::NangoError::BadRequest(
                    "connection_id is required for reconnect mode".to_string(),
                )
            })?;

            let can_manage = state
                .store
                .can_manage_connection(&auth, &user_id, connection_id, &body.integration_id)
                .await?;

            if !can_manage {
                return Err(crate::error::NangoError::Forbidden(
                    "connection not found or permission denied".to_string(),
                ));
            }

            let reconnect_req = anlg_nango::ReconnectSessionRequest {
                connection_id: connection_id.to_string(),
                integration_id: body.integration_id.clone(),
                integrations_config_defaults: crate::integrations::integrations_config_defaults(
                    &body.integration_id,
                ),
            };

            let session = state.nango.reconnect_session(reconnect_req).await?;

            return Ok(Json(SessionResponse {
                token: session.token,
                expires_at: session.expires_at,
                mode: "reconnect".to_string(),
                connection_id: Some(connection_id.to_string()),
            }));
        }
        SessionMode::Auto => {
            let existing = if let Some(ws_id) = body.workspace_id {
                state
                    .store
                    .lookup_connection_scoped(&auth, &user_id, &body.integration_id, Some(ws_id))
                    .await?
            } else {
                state
                    .store
                    .lookup_personal_connection(&auth, &user_id, &body.integration_id)
                    .await?
            };
            if let Some(existing) = existing {
                if !state
                    .store
                    .can_manage_connection(
                        &auth,
                        &user_id,
                        &existing.connection_id,
                        &body.integration_id,
                    )
                    .await?
                {
                    return Err(crate::error::NangoError::Forbidden(
                        "connection permission denied".to_string(),
                    ));
                }
                let reconnect_req = anlg_nango::ReconnectSessionRequest {
                    connection_id: existing.connection_id.clone(),
                    integration_id: body.integration_id.clone(),
                    integrations_config_defaults: crate::integrations::integrations_config_defaults(
                        &body.integration_id,
                    ),
                };

                match state.nango.reconnect_session(reconnect_req).await {
                    Ok(session) => {
                        return Ok(Json(SessionResponse {
                            token: session.token,
                            expires_at: session.expires_at,
                            mode: "reconnect".to_string(),
                            connection_id: Some(existing.connection_id),
                        }));
                    }
                    Err(anlg_nango::Error::Api(404, _response_body)) => {
                        tracing::warn!(
                            anarlog.connection.status = %existing.status,
                            "reconnect session failed with not found, cleaning stale local row"
                        );
                        state
                            .store
                            .delete_connection_by_connection(
                                &body.integration_id,
                                &existing.connection_id,
                            )
                            .await?;
                    }
                    Err(err) => {
                        return Err(err.into());
                    }
                }
            }
        }
    }

    let email = auth.claims.email;

    let mut tags = std::collections::HashMap::new();
    tags.insert("end_user_id".to_string(), user_id.clone());
    if let Some(ref e) = email {
        tags.insert("end_user_email".to_string(), e.clone());
    }
    let organization = body.workspace_id.map(|workspace_id| {
        let workspace_id_str = workspace_id.to_string();
        tags.insert(
            "end_user_organization_id".to_string(),
            workspace_id_str.clone(),
        );
        let display_name = auth.shots.as_ref().and_then(|shots| {
            shots
                .workspaces
                .iter()
                .find(|ws| ws.workspace_id == workspace_id)
                .map(|ws| ws.name.clone())
        });
        anlg_nango::Organization {
            id: workspace_id_str,
            display_name,
        }
    });

    let req = anlg_nango::CreateConnectSessionRequest {
        end_user: anlg_nango::EndUser {
            id: user_id,
            display_name: None,
            email,
            tags: Some(tags),
        },
        organization,
        allowed_integrations: Some(vec![body.integration_id.clone()]),
        integrations_config_defaults: crate::integrations::integrations_config_defaults(
            &body.integration_id,
        ),
    };

    let session = state.nango.create_connect_session(req).await?;

    Ok(Json(SessionResponse {
        token: session.token,
        expires_at: session.expires_at,
        mode: "connect".to_string(),
        connection_id: None,
    }))
}
