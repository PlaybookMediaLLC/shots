use anlg_cloud_db::{Database, Principal};
use axum::{
    Json, Router,
    body::Body,
    extract::{Path, Request, State},
    http::{HeaderMap, StatusCode},
    middleware::{self, Next},
    response::{IntoResponse, Response},
    routing::{get, post},
};
use sea_orm::{ConnectionTrait, DbBackend, Statement};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use uuid::Uuid;

const SERVICE_TOKEN_HEADER: &str = "x-hub-internal-service";

#[derive(Clone)]
pub struct InternalState {
    database: Database,
    token_hash: [u8; 32],
}

impl InternalState {
    pub fn new(database: Database, service_token: &str) -> Result<Self, String> {
        let trimmed = service_token.trim();
        if trimmed.len() < 32 {
            return Err("HUB_INTERNAL_SERVICE_TOKEN must contain at least 32 bytes".into());
        }
        Ok(Self {
            database,
            token_hash: Sha256::digest(trimmed.as_bytes()).into(),
        })
    }

    fn verify_token(&self, headers: &HeaderMap) -> bool {
        let Some(raw) = headers
            .get(SERVICE_TOKEN_HEADER)
            .and_then(|v| v.to_str().ok())
        else {
            return false;
        };
        let candidate: [u8; 32] = Sha256::digest(raw.as_bytes()).into();
        let mut diff = 0u8;
        for (a, b) in self.token_hash.iter().zip(candidate.iter()) {
            diff |= a ^ b;
        }
        diff == 0
    }
}

async fn require_internal_service(
    State(state): State<InternalState>,
    request: Request<Body>,
    next: Next,
) -> Response {
    if !state.verify_token(request.headers()) {
        return (
            StatusCode::UNAUTHORIZED,
            [("cache-control", "no-store")],
            Json(json!({ "error": "unauthorized" })),
        )
            .into_response();
    }
    next.run(request).await
}

pub fn router(state: InternalState) -> Router {
    Router::new()
        .route("/resources", post(resource_action))
        .route(
            "/nango/connections",
            post(upsert_nango_connection).delete(delete_nango_connection),
        )
        .route(
            "/accounts/{account_user_id}/deletion-blockers",
            get(deletion_blockers),
        )
        .route(
            "/accounts/{account_user_id}/deletion",
            post(begin_account_deletion).get(account_deletion_status),
        )
        .route_layer(middleware::from_fn_with_state(
            state.clone(),
            require_internal_service,
        ))
        .with_state(state)
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct PrincipalPayload {
    account_user_id: Uuid,
    email: String,
    revision: String,
    session_id: String,
    #[serde(default)]
    entitlements: Vec<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ResourceActionRequest {
    principal: PrincipalPayload,
    action: String,
    #[serde(default)]
    resource_type: String,
    #[serde(default)]
    source_id: String,
    #[serde(default)]
    title: String,
    payload: Option<Value>,
    workspace_id: Option<Uuid>,
    share_id: Option<Uuid>,
    #[serde(default)]
    email: String,
    guest_id: Option<Uuid>,
}

async fn resource_action(
    State(state): State<InternalState>,
    Json(body): Json<ResourceActionRequest>,
) -> Response {
    let principal = Principal::User {
        user_id: body.principal.account_user_id,
        session_id: body.principal.session_id,
        revision: body.principal.revision,
        email: body.principal.email,
        entitlements: body.principal.entitlements,
    };

    let (rpc_name, args) = match body.action.as_str() {
        "list" => (
            "list_shared_resources",
            json!({ "p_resource_type": body.resource_type }),
        ),
        "publish" => (
            "upsert_shared_resource",
            json!({
                "p_resource_type": body.resource_type,
                "p_source_id": body.source_id,
                "p_title": body.title,
                "p_payload": body.payload.unwrap_or_else(|| json!({})),
                "p_general_workspace_id": body.workspace_id,
            }),
        ),
        "guests" => {
            let Some(share_id) = body.share_id else {
                return (
                    StatusCode::BAD_REQUEST,
                    Json(json!({ "error": "share_id_required" })),
                )
                    .into_response();
            };
            (
                "list_shared_resource_guests",
                json!({ "p_share_id": share_id }),
            )
        }
        "invite" => {
            let Some(share_id) = body.share_id else {
                return (
                    StatusCode::BAD_REQUEST,
                    Json(json!({ "error": "share_id_required" })),
                )
                    .into_response();
            };
            (
                "grant_shared_resource_access",
                json!({ "p_share_id": share_id, "p_invitee_email": body.email }),
            )
        }
        "revoke" => {
            let Some(guest_id) = body.guest_id else {
                return (
                    StatusCode::BAD_REQUEST,
                    Json(json!({ "error": "guest_id_required" })),
                )
                    .into_response();
            };
            (
                "revoke_shared_resource_access",
                json!({ "p_guest_id": guest_id }),
            )
        }
        "delete" => {
            let Some(share_id) = body.share_id else {
                return (
                    StatusCode::BAD_REQUEST,
                    Json(json!({ "error": "share_id_required" })),
                )
                    .into_response();
            };
            ("delete_shared_resource", json!({ "p_share_id": share_id }))
        }
        _ => {
            return (
                StatusCode::BAD_REQUEST,
                Json(json!({ "error": "unknown_action" })),
            )
                .into_response();
        }
    };

    match state
        .database
        .rpc::<Value>(&principal, rpc_name, &args)
        .await
    {
        Ok(value) => (StatusCode::OK, [("cache-control", "no-store")], Json(value)).into_response(),
        Err(error) => map_db_error(error),
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct UpsertNangoRequest {
    account_user_id: Uuid,
    workspace_id: Option<Uuid>,
    integration_id: String,
    connection_id: String,
    provider: String,
}

async fn upsert_nango_connection(
    State(state): State<InternalState>,
    Json(body): Json<UpsertNangoRequest>,
) -> Response {
    let result: Result<(), anlg_cloud_db::Error> = async {
        let tx = state.database.transaction(&Principal::Service).await?;
        tx.execute_raw(Statement::from_sql_and_values(
            DbBackend::Postgres,
            "SELECT founder_hub.upsert_workspace_nango_connection($1, $2, $3, $4, $5)",
            [
                body.account_user_id.into(),
                body.workspace_id.into(),
                body.integration_id.into(),
                body.connection_id.into(),
                body.provider.into(),
            ],
        ))
        .await?;
        tx.commit().await?;
        Ok(())
    }
    .await;
    match result {
        Ok(()) => StatusCode::NO_CONTENT.into_response(),
        Err(error) => map_db_error(error),
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct DeleteNangoRequest {
    account_user_id: Uuid,
    workspace_id: Option<Uuid>,
    integration_id: String,
    connection_id: String,
}

async fn delete_nango_connection(
    State(state): State<InternalState>,
    Json(body): Json<DeleteNangoRequest>,
) -> Response {
    let result: Result<(), anlg_cloud_db::Error> = async {
        let tx = state.database.transaction(&Principal::Service).await?;
        tx.execute_raw(Statement::from_sql_and_values(
            DbBackend::Postgres,
            "SELECT founder_hub.delete_nango_connection_for_user($1, $2, $3, $4)",
            [
                body.account_user_id.into(),
                body.workspace_id.into(),
                body.integration_id.into(),
                body.connection_id.into(),
            ],
        ))
        .await?;
        tx.commit().await?;
        Ok(())
    }
    .await;
    match result {
        Ok(()) => StatusCode::NO_CONTENT.into_response(),
        Err(error) => map_db_error(error),
    }
}

#[derive(Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct DeletionBlocker {
    #[serde(alias = "workspace_id")]
    workspace_id: String,
    #[serde(alias = "organization_id")]
    organization_id: String,
}

async fn deletion_blockers(
    State(state): State<InternalState>,
    Path(account_user_id): Path<Uuid>,
) -> Response {
    match state
        .database
        .rpc::<Vec<DeletionBlocker>>(
            &Principal::Service,
            "list_account_deletion_blockers",
            &json!({ "p_account_user_id": account_user_id }),
        )
        .await
    {
        Ok(blockers) => (
            StatusCode::OK,
            [("cache-control", "no-store")],
            Json(json!({ "blockers": blockers })),
        )
            .into_response(),
        Err(error) => map_db_error(error),
    }
}

async fn begin_account_deletion(
    State(state): State<InternalState>,
    Path(account_user_id): Path<Uuid>,
) -> Response {
    let result: Result<&'static str, anlg_cloud_db::Error> = async {
        let tx = state.database.transaction(&Principal::Service).await?;
        let exists = tx
            .query_one_raw(Statement::from_sql_and_values(
                DbBackend::Postgres,
                "SELECT 1 FROM founder_hub_identity.users WHERE id = $1",
                [account_user_id.into()],
            ))
            .await?;
        if exists.is_none() {
            tx.commit().await?;
            return Ok("complete");
        }
        tx.execute_raw(Statement::from_sql_and_values(
            DbBackend::Postgres,
            "DELETE FROM founder_hub.nango_connections WHERE user_id = $1 AND workspace_id IS NULL",
            [account_user_id.into()],
        ))
        .await?;
        tx.execute_raw(Statement::from_sql_and_values(
            DbBackend::Postgres,
            "SELECT founder_hub.begin_account_deletion($1)",
            [account_user_id.into()],
        ))
        .await?;
        tx.commit().await?;
        Ok("pending")
    }
    .await;
    match result {
        Ok(state_str) => (
            StatusCode::OK,
            [("cache-control", "no-store")],
            Json(json!({ "state": state_str })),
        )
            .into_response(),
        Err(error) => map_db_error(error),
    }
}

async fn account_deletion_status(
    State(state): State<InternalState>,
    Path(account_user_id): Path<Uuid>,
) -> Response {
    let result: Result<&'static str, anlg_cloud_db::Error> = async {
        let tx = state.database.transaction(&Principal::Service).await?;
        let exists = tx
            .query_one_raw(Statement::from_sql_and_values(
                DbBackend::Postgres,
                "SELECT 1 FROM founder_hub_identity.users WHERE id = $1",
                [account_user_id.into()],
            ))
            .await?;
        tx.commit().await?;
        Ok(if exists.is_some() {
            "pending"
        } else {
            "complete"
        })
    }
    .await;
    match result {
        Ok(state_str) => (
            StatusCode::OK,
            [("cache-control", "no-store")],
            Json(json!({ "state": state_str })),
        )
            .into_response(),
        Err(error) => map_db_error(error),
    }
}

fn map_db_error(error: anlg_cloud_db::Error) -> Response {
    tracing::warn!(%error, "hub_internal_db_error");
    let message = error.to_string();
    let status = if message.contains("42501") || message.contains("permission denied") {
        StatusCode::FORBIDDEN
    } else if message.contains("22023") || message.contains("22P02") {
        StatusCode::BAD_REQUEST
    } else if message.contains("40001") {
        StatusCode::CONFLICT
    } else {
        StatusCode::BAD_GATEWAY
    };
    (
        status,
        [("cache-control", "no-store")],
        Json(json!({ "error": "hub_internal_error" })),
    )
        .into_response()
}

#[cfg(test)]
mod tests {
    use super::*;
    use tower::ServiceExt;

    #[tokio::test]
    async fn internal_router_rejects_missing_or_wrong_service_token() {
        let db = Database::new("postgres://postgres:postgres@127.0.0.1:5432/postgres").unwrap();
        assert!(InternalState::new(db.clone(), "too-short").is_err());
        let state = InternalState::new(db, "hub-internal-service-token-thirty-two-bytes").unwrap();
        let app = router(state);

        let missing = Request::builder()
            .method("GET")
            .uri("/accounts/dd26c713-2b48-4a8a-b3aa-91af23298eed/deletion")
            .body(Body::empty())
            .unwrap();
        assert_eq!(
            app.clone().oneshot(missing).await.unwrap().status(),
            StatusCode::UNAUTHORIZED
        );

        let wrong = Request::builder()
            .method("GET")
            .uri("/accounts/dd26c713-2b48-4a8a-b3aa-91af23298eed/deletion")
            .header(
                SERVICE_TOKEN_HEADER,
                "wrong-token-value-thirty-two-bytes-long",
            )
            .body(Body::empty())
            .unwrap();
        assert_eq!(
            app.oneshot(wrong).await.unwrap().status(),
            StatusCode::UNAUTHORIZED
        );
    }
}
