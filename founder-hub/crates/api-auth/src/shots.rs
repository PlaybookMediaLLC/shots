use std::collections::HashMap;
use std::sync::{Arc, RwLock};
use std::time::{Duration, Instant};

use anlg_session_auth::{Claims, SubscriptionStatus, server::Error};
use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use uuid::Uuid;

const SESSION_CACHE_TTL: Duration = Duration::from_secs(10);
const REVOCATION_TOMBSTONE_TTL: Duration = Duration::from_secs(30);
const SESSION_CACHE_MAX_ENTRIES: usize = 2048;
const MAX_DRAIN_BYTES: usize = 4096;

#[derive(Default)]
struct SessionCache {
    entries: HashMap<[u8; 32], (Instant, Arc<ShotsSession>)>,
    revoked: HashMap<[u8; 32], Instant>,
    /// Fail-closed high-water mark set if `revoked` ever reaches capacity:
    /// clears `entries` and prevents any in-flight `authenticate()` started at
    /// or before this instant from re-inserting into `entries`.
    revoked_all_before: Option<Instant>,
}

fn token_key(token: &str) -> [u8; 32] {
    Sha256::digest(token.as_bytes()).into()
}

/// Hosted Founder Hub action type for Shots workspace AI credit metering.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum CreditAction {
    Llm,
    Stt,
    Research,
    Diarization,
}

#[derive(Clone)]
pub struct ShotsAuth {
    client: reqwest::Client,
    origin: reqwest::Url,
    service_token: reqwest::header::HeaderValue,
    authority: Option<crate::ShotsAuthority>,
    session_cache: Arc<RwLock<SessionCache>>,
}

#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ShotsUser {
    pub id: String,
    pub email: String,
    pub name: String,
    pub image: Option<String>,
}

#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ShotsWorkspace {
    pub organization_id: String,
    pub workspace_id: Uuid,
    pub owner_user_id: Uuid,
    pub name: String,
    pub role: String,
    pub permissions: Vec<String>,
    pub features: HashMap<String, bool>,
    pub owner: ShotsMember,
    pub members: Vec<ShotsMember>,
}

#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ShotsMember {
    pub email_verified: bool,
    pub created_at: DateTime<Utc>,
    pub user: ShotsUser,
    pub account_user_id: Uuid,
    pub role: String,
    #[serde(default)]
    pub permissions: Vec<String>,
}

#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ShotsSession {
    pub email_verified: bool,
    pub revision: String,
    pub created_at: DateTime<Utc>,
    pub user: ShotsUser,
    pub account_user_id: Uuid,
    pub session_id: String,
    pub expires_at: DateTime<Utc>,
    pub workspaces: Vec<ShotsWorkspace>,
    #[serde(skip)]
    access_token: String,
}

impl ShotsSession {
    pub fn principal(&self) -> anlg_cloud_db::Principal {
        anlg_cloud_db::Principal::User {
            user_id: self.account_user_id,
            session_id: self.session_id.clone(),
            revision: self.revision.clone(),
            email: self.user.email.clone(),
            entitlements: self.claims().entitlements,
        }
    }

    pub fn access_token(&self) -> &str {
        &self.access_token
    }

    pub fn allows(&self, workspace_id: &str, permission: &str) -> bool {
        if workspace_id == self.account_user_id.to_string() {
            return true;
        }
        self.workspaces.iter().any(|workspace| {
            workspace.workspace_id.to_string() == workspace_id
                && workspace
                    .permissions
                    .iter()
                    .any(|value| value == "workspace:read")
                && workspace
                    .permissions
                    .iter()
                    .any(|value| value == permission)
        })
    }

    pub fn claims(&self) -> Claims {
        let paid = self.workspaces.iter().any(|workspace| {
            (workspace.features.get("founder_hub:pro") == Some(&true)
                || workspace.features.get("workspace:paid") == Some(&true))
                && workspace
                    .permissions
                    .iter()
                    .any(|permission| permission == "workspace:read")
        });
        Claims {
            sub: self.account_user_id.to_string(),
            email: Some(self.user.email.clone()),
            entitlements: if paid {
                vec!["hyprnote_pro".into()]
            } else {
                vec![]
            },
            subscription_status: paid.then_some(SubscriptionStatus::Active),
            trial_end: None,
            has_payment_method: None,
            referral_extension: None,
        }
    }
}

impl ShotsAuth {
    pub fn new(origin: &str, service_token: &str) -> Result<Self, String> {
        if service_token.len() < 32 {
            return Err("SHOTS_AUTH_SERVICE_TOKEN must contain at least 32 bytes".into());
        }
        let mut service_token = reqwest::header::HeaderValue::from_str(service_token)
            .map_err(|_| "SHOTS_AUTH_SERVICE_TOKEN is invalid")?;
        service_token.set_sensitive(true);
        let origin = reqwest::Url::parse(origin).map_err(|_| "SHOTS_AUTH_URL is invalid")?;
        let local = matches!(origin.host_str(), Some("localhost" | "127.0.0.1" | "[::1]"));
        if !(origin.scheme() == "https" || origin.scheme() == "http" && local)
            || !origin.username().is_empty()
            || origin.password().is_some()
            || origin.query().is_some()
            || origin.fragment().is_some()
            || origin.path() != "/"
        {
            return Err(
                "SHOTS_AUTH_URL must be an HTTPS origin (HTTP is allowed only on loopback)".into(),
            );
        }
        let client = reqwest::Client::builder()
            .redirect(reqwest::redirect::Policy::none())
            .timeout(Duration::from_secs(10))
            .build()
            .map_err(|_| "could not create Shots auth client")?;
        Ok(Self {
            client,
            origin,
            service_token,
            authority: None,
            session_cache: Arc::new(RwLock::new(SessionCache::default())),
        })
    }

    pub fn with_authority(mut self, authority: crate::ShotsAuthority) -> Self {
        self.authority = Some(authority);
        self
    }

    /// Authenticates directly against Shots without consulting the short-lived
    /// in-memory session cache (used by Cloud API / Cloud MCP connector routes
    /// and live sync/witness revalidation so session revocations take effect
    /// immediately).
    pub async fn authenticate_live(&self, token: &str) -> Result<crate::AuthContext, Error> {
        let started_at = Instant::now();
        let session = match self.session(token).await {
            Ok(session) => session,
            Err(Error::InvalidToken) => {
                self.evict_cached_session_if_present(token);
                return Err(Error::InvalidToken);
            }
            Err(err) => {
                self.invalidate_cached_entry_if_present(token);
                return Err(err);
            }
        };
        let authority = match self.authority.as_ref() {
            Some(authority) => authority,
            None => {
                self.invalidate_cached_entry_if_present(token);
                return Err(Error::AuthorityUnavailable);
            }
        };
        if let Err(err) = authority.project(&session).await {
            self.invalidate_cached_entry_if_present(token);
            return Err(err);
        }
        self.refresh_cached_entry_if_present(token, &session, started_at);
        Ok(crate::AuthContext {
            token: token.to_owned(),
            claims: session.claims(),
            shots: Some(session),
        })
    }

    pub async fn authenticate(&self, token: &str) -> Result<crate::AuthContext, Error> {
        let key = token_key(token);
        let started_at = Instant::now();
        let wall_now = Utc::now();
        let cached = {
            let guard = match self.session_cache.read() {
                Ok(guard) => guard,
                Err(poisoned) => poisoned.into_inner(),
            };
            let is_revoked = guard
                .revoked
                .get(&key)
                .is_some_and(|until| *until > started_at);
            if is_revoked {
                None
            } else {
                guard.entries.get(&key).and_then(|(expires_at, session)| {
                    if *expires_at > started_at && session.expires_at > wall_now {
                        Some(Arc::clone(session))
                    } else {
                        None
                    }
                })
            }
        };

        let session = match cached {
            Some(session) => (*session).clone(),
            None => {
                let fresh = self.session(token).await?;
                self.authority
                    .as_ref()
                    .ok_or(Error::AuthorityUnavailable)?
                    .project(&fresh)
                    .await?;
                let inserted_at = Instant::now();
                let mut guard = match self.session_cache.write() {
                    Ok(guard) => guard,
                    Err(poisoned) => {
                        let mut inner = poisoned.into_inner();
                        inner.entries.clear();
                        inner.revoked.clear();
                        inner
                    }
                };
                // If logout() evicted this token (or overflowed revocations) while
                // authenticate() was awaiting, do not re-insert the revoked session.
                let revoked_during_flight = guard
                    .revoked
                    .get(&key)
                    .is_some_and(|until| *until > inserted_at)
                    || guard
                        .revoked_all_before
                        .is_some_and(|cutoff| started_at <= cutoff);
                if !revoked_during_flight {
                    if guard.entries.len() >= SESSION_CACHE_MAX_ENTRIES {
                        guard
                            .entries
                            .retain(|_, (expires_at, _)| *expires_at > inserted_at);
                        guard.revoked.retain(|_, until| *until > inserted_at);
                        if guard.entries.len() >= SESSION_CACHE_MAX_ENTRIES {
                            let evict_count = (SESSION_CACHE_MAX_ENTRIES / 4).max(1);
                            let mut by_expiry: Vec<([u8; 32], Instant)> = guard
                                .entries
                                .iter()
                                .map(|(k, (exp, _))| (*k, *exp))
                                .collect();
                            by_expiry.sort_by_key(|(_, exp)| *exp);
                            for (old_key, _) in by_expiry.into_iter().take(evict_count) {
                                guard.entries.remove(&old_key);
                            }
                        }
                    }
                    let remaining_session = (fresh.expires_at - Utc::now())
                        .to_std()
                        .unwrap_or(Duration::ZERO);
                    let ttl = SESSION_CACHE_TTL.min(remaining_session);
                    if !ttl.is_zero() {
                        guard
                            .entries
                            .insert(key, (inserted_at + ttl, Arc::new(fresh.clone())));
                    }
                }
                fresh
            }
        };
        Ok(crate::AuthContext {
            token: token.to_owned(),
            claims: session.claims(),
            shots: Some(session),
        })
    }

    fn has_cached_entry(&self, key: &[u8; 32]) -> bool {
        let guard = match self.session_cache.read() {
            Ok(guard) => guard,
            Err(poisoned) => poisoned.into_inner(),
        };
        guard.entries.contains_key(key)
    }

    fn invalidate_cached_entry_if_present(&self, token: &str) {
        let key = token_key(token);
        if !self.has_cached_entry(&key) {
            return;
        }
        let mut guard = match self.session_cache.write() {
            Ok(guard) => guard,
            Err(poisoned) => {
                let mut inner = poisoned.into_inner();
                inner.entries.clear();
                inner.revoked.clear();
                inner.revoked_all_before = Some(Instant::now());
                inner
            }
        };
        guard.entries.remove(&key);
    }

    fn refresh_cached_entry_if_present(
        &self,
        token: &str,
        fresh: &ShotsSession,
        started_at: Instant,
    ) {
        let key = token_key(token);
        if !self.has_cached_entry(&key) {
            return;
        }
        let now = Instant::now();
        let mut guard = match self.session_cache.write() {
            Ok(guard) => guard,
            Err(poisoned) => {
                let mut inner = poisoned.into_inner();
                inner.entries.clear();
                inner.revoked.clear();
                inner.revoked_all_before = Some(now);
                inner
            }
        };
        if !guard.entries.contains_key(&key) {
            return;
        }
        let revoked = guard.revoked.get(&key).is_some_and(|until| *until > now)
            || guard
                .revoked_all_before
                .is_some_and(|cutoff| started_at <= cutoff);
        if revoked {
            guard.entries.remove(&key);
            return;
        }
        let remaining_session = (fresh.expires_at - Utc::now())
            .to_std()
            .unwrap_or(Duration::ZERO);
        let ttl = SESSION_CACHE_TTL.min(remaining_session);
        if ttl.is_zero() {
            guard.entries.remove(&key);
        } else {
            guard
                .entries
                .insert(key, (now + ttl, Arc::new(fresh.clone())));
        }
    }

    fn record_revocation(guard: &mut SessionCache, key: [u8; 32], now: Instant) {
        guard.revoked.retain(|_, until| *until > now);
        if guard.revoked.len() < SESSION_CACHE_MAX_ENTRIES {
            guard.revoked.insert(key, now + REVOCATION_TOMBSTONE_TTL);
        } else {
            // Fail closed on tombstone saturation: drop all cached entries and
            // reject re-caching for any authenticate() call already in flight.
            guard.entries.clear();
            guard.revoked_all_before = Some(now);
        }
    }

    fn evict_cached_session_if_present(&self, token: &str) {
        let key = token_key(token);
        if !self.has_cached_entry(&key) {
            return;
        }
        let now = Instant::now();
        let mut guard = match self.session_cache.write() {
            Ok(guard) => guard,
            Err(poisoned) => {
                let mut inner = poisoned.into_inner();
                inner.entries.clear();
                inner.revoked.clear();
                inner.revoked_all_before = Some(now);
                inner
            }
        };
        if guard.entries.remove(&key).is_some() {
            Self::record_revocation(&mut guard, key, now);
        }
    }

    pub fn evict_cached_session(&self, token: &str) {
        let key = token_key(token);
        let now = Instant::now();
        let mut guard = match self.session_cache.write() {
            Ok(guard) => guard,
            Err(poisoned) => {
                let mut inner = poisoned.into_inner();
                inner.entries.clear();
                inner.revoked.clear();
                inner.revoked_all_before = Some(now);
                inner
            }
        };
        guard.entries.remove(&key);
        Self::record_revocation(&mut guard, key, now);
    }

    /// Consumes workspace AI credits in Shots for hosted Hub LLM/STT/research calls.
    /// Returns `Ok(true)` when debited, `Ok(false)` when quota/entitlement is exhausted,
    /// and `Err(...)` when inputs/auth are invalid or the Shots authority is unavailable.
    pub async fn consume_credits(
        &self,
        token: &str,
        workspace_id: Uuid,
        credits: u32,
        action: CreditAction,
    ) -> Result<bool, Error> {
        if credits == 0 || credits > 10_000 {
            return Err(Error::InvalidToken);
        }
        let mut headers = reqwest::header::HeaderMap::new();
        headers.insert(
            reqwest::header::CONTENT_TYPE,
            reqwest::header::HeaderValue::from_static("application/json"),
        );
        let org_header = reqwest::header::HeaderValue::from_str(&workspace_id.to_string())
            .map_err(|_| Error::InvalidToken)?;
        headers.insert("x-shots-organization-id", org_header);
        let body = serde_json::to_vec(&serde_json::json!({
            "credits": credits,
            "action": action,
        }))
        .map_err(|_| Error::AuthorityUnavailable)?;
        let mut response = self
            .forward(
                token,
                "credits/consume",
                None,
                reqwest::Method::POST,
                headers,
                body,
                Duration::from_secs(3),
            )
            .await
            .map_err(|_| Error::AuthorityUnavailable)?;
        let status = response.status().as_u16();
        let mut drained = 0usize;
        while drained < MAX_DRAIN_BYTES {
            match response.chunk().await {
                Ok(Some(chunk)) => drained += chunk.len(),
                _ => break,
            }
        }
        match status {
            200..=299 => Ok(true),
            400 | 401 | 403 => Err(Error::InvalidToken),
            402 | 429 => Ok(false),
            _ => Err(Error::AuthorityUnavailable),
        }
    }

    pub fn origin(&self) -> &reqwest::Url {
        &self.origin
    }

    /// Forwards a gateway request to `/api/founder-hub/{path}` with the service credential,
    /// waiting up to `timeout` for the whole response. Credentials in `headers` are dropped.
    #[allow(clippy::too_many_arguments)]
    pub async fn forward(
        &self,
        token: &str,
        path: &str,
        query: Option<&str>,
        method: reqwest::Method,
        mut headers: reqwest::header::HeaderMap,
        body: Vec<u8>,
        timeout: Duration,
    ) -> Result<reqwest::Response, reqwest::Error> {
        let mut url = self
            .origin
            .join(&format!("/api/founder-hub/{path}"))
            .expect("validated Founder Hub path");
        url.set_query(query);
        headers.remove(reqwest::header::AUTHORIZATION);
        headers.remove("x-shots-founder-hub-service");
        self.client
            .request(method, url)
            .timeout(timeout)
            .headers(headers)
            .header("x-shots-founder-hub-service", &self.service_token)
            .bearer_auth(token)
            .body(body)
            .send()
            .await
    }

    pub async fn logout(&self, token: &str) -> Result<(), Error> {
        self.evict_cached_session(token);
        let response = self
            .client
            .post(
                self.origin
                    .join("api/founder-hub/logout")
                    .expect("fixed path"),
            )
            .header("x-shots-founder-hub-service", &self.service_token)
            .bearer_auth(token)
            .send()
            .await
            .map_err(|_| Error::AuthorityUnavailable)?;
        if response.status().is_success() || response.status().as_u16() == 401 {
            Ok(())
        } else {
            Err(Error::AuthorityUnavailable)
        }
    }

    pub async fn session(&self, token: &str) -> Result<ShotsSession, Error> {
        let response = self
            .client
            .get(
                self.origin
                    .join("api/founder-hub/session")
                    .expect("fixed path"),
            )
            .bearer_auth(token)
            .header("x-shots-founder-hub-service", &self.service_token)
            .send()
            .await
            .map_err(|_| Error::AuthorityUnavailable)?;
        Self::read_session(response, token).await
    }

    pub async fn key_session(
        &self,
        user_id: &str,
        session_id: &str,
    ) -> Result<crate::AuthContext, Error> {
        let response = self
            .client
            .post(
                self.origin
                    .join("api/founder-hub/key-session")
                    .expect("fixed path"),
            )
            .header("x-shots-founder-hub-service", &self.service_token)
            .json(&serde_json::json!({ "userId": user_id, "sessionId": session_id }))
            .send()
            .await
            .map_err(|_| Error::AuthorityUnavailable)?;
        let session = Self::read_session(response, "").await?;
        if session.user.id != user_id || session.session_id != session_id {
            return Err(Error::InvalidToken);
        }
        self.connector_context(session).await
    }

    pub async fn connector_session(&self, token: &str) -> Result<crate::AuthContext, Error> {
        let response = self
            .client
            .get(
                self.origin
                    .join("api/founder-hub/connector-session")
                    .expect("fixed path"),
            )
            .header("x-shots-founder-hub-service", &self.service_token)
            .bearer_auth(token)
            .send()
            .await
            .map_err(|_| Error::AuthorityUnavailable)?;
        self.connector_context(Self::read_session(response, "").await?)
            .await
    }

    async fn connector_context(&self, session: ShotsSession) -> Result<crate::AuthContext, Error> {
        self.authority
            .as_ref()
            .ok_or(Error::AuthorityUnavailable)?
            .project(&session)
            .await?;
        Ok(crate::AuthContext {
            claims: session.claims(),
            token: String::new(),
            shots: Some(session),
        })
    }

    pub async fn internal_changes(
        &self,
        after: i64,
        limit: usize,
    ) -> Result<crate::ChangesPage, String> {
        let mut url = self
            .origin
            .join("api/founder-hub/internal/changes")
            .map_err(|e| e.to_string())?;
        url.query_pairs_mut()
            .append_pair("after", &after.to_string())
            .append_pair("limit", &limit.to_string());
        let response = self
            .client
            .get(url)
            .header("x-shots-founder-hub-service", &self.service_token)
            .send()
            .await
            .map_err(|e| e.to_string())?;
        if !response.status().is_success() {
            return Err(format!(
                "internal changes failed with {}",
                response.status()
            ));
        }
        response.json().await.map_err(|e| e.to_string())
    }

    pub async fn internal_account_snapshot(
        &self,
        account_user_id: Uuid,
    ) -> Result<Option<serde_json::Value>, String> {
        let url = self
            .origin
            .join(&format!(
                "api/founder-hub/internal/accounts/{account_user_id}"
            ))
            .map_err(|e| e.to_string())?;
        let response = self
            .client
            .get(url)
            .header("x-shots-founder-hub-service", &self.service_token)
            .send()
            .await
            .map_err(|e| e.to_string())?;
        if response.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(None);
        }
        if !response.status().is_success() {
            return Err(format!(
                "internal account snapshot failed with {}",
                response.status()
            ));
        }
        response.json().await.map(Some).map_err(|e| e.to_string())
    }

    pub async fn internal_workspace_snapshot(
        &self,
        workspace_id: Uuid,
    ) -> Result<Option<serde_json::Value>, String> {
        let url = self
            .origin
            .join(&format!(
                "api/founder-hub/internal/workspaces/{workspace_id}"
            ))
            .map_err(|e| e.to_string())?;
        let response = self
            .client
            .get(url)
            .header("x-shots-founder-hub-service", &self.service_token)
            .send()
            .await
            .map_err(|e| e.to_string())?;
        if response.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(None);
        }
        if !response.status().is_success() {
            return Err(format!(
                "internal workspace snapshot failed with {}",
                response.status()
            ));
        }
        response.json().await.map(Some).map_err(|e| e.to_string())
    }

    pub async fn internal_workspaces_page(
        &self,
        after: Option<&str>,
        limit: usize,
    ) -> Result<crate::WorkspacesPage, String> {
        let mut url = self
            .origin
            .join("api/founder-hub/internal/workspaces")
            .map_err(|e| e.to_string())?;
        {
            let mut pairs = url.query_pairs_mut();
            if let Some(after) = after.filter(|v| !v.is_empty()) {
                pairs.append_pair("after", after);
            }
            pairs.append_pair("limit", &limit.to_string());
        }
        let response = self
            .client
            .get(url)
            .header("x-shots-founder-hub-service", &self.service_token)
            .send()
            .await
            .map_err(|e| e.to_string())?;
        if !response.status().is_success() {
            return Err(format!(
                "internal workspaces page failed with {}",
                response.status()
            ));
        }
        response.json().await.map_err(|e| e.to_string())
    }

    async fn read_session(response: reqwest::Response, token: &str) -> Result<ShotsSession, Error> {
        if matches!(response.status().as_u16(), 401 | 403) {
            return Err(Error::InvalidToken);
        }
        if !response.status().is_success() {
            return Err(Error::AuthorityUnavailable);
        }
        let mut response = response;
        let mut body = Vec::new();
        while let Some(chunk) = response
            .chunk()
            .await
            .map_err(|_| Error::AuthorityUnavailable)?
        {
            if body.len() + chunk.len() > 1024 * 1024 {
                return Err(Error::AuthorityUnavailable);
            }
            body.extend_from_slice(&chunk);
        }
        let mut session: ShotsSession =
            serde_json::from_slice(&body).map_err(|_| Error::AuthorityUnavailable)?;
        if session.account_user_id.is_nil()
            || session.user.id.is_empty()
            || session.session_id.is_empty()
            || session.expires_at <= Utc::now()
            || session.revision.parse::<u64>().is_err()
            || session.workspaces.iter().any(|workspace| {
                workspace.workspace_id.is_nil()
                    || workspace.owner_user_id != workspace.owner.account_user_id
            })
        {
            return Err(Error::InvalidToken);
        }
        session.access_token = token.to_owned();
        Ok(session)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use wiremock::{
        Mock, MockServer, ResponseTemplate,
        matchers::{header, method, path},
    };

    #[tokio::test]
    async fn shots_rechecks_authority_and_maps_identity_without_trusting_token_claims() {
        let server = MockServer::start().await;
        let auth = crate::AuthState::new().with_shots(Some(
            ShotsAuth::new(&server.uri(), "test-shots-service-token-thirty-two-bytes").unwrap(),
        ));
        let owner = serde_json::json!({
            "emailVerified": true,
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {"id": "shots-user", "email": "person@example.test", "name": "Person", "image": null},
            "accountUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
            "role": "owner", "permissions": ["workspace:read", "artifact:edit"]
        });
        let body = serde_json::json!({
            "emailVerified": true,
            "revision": "1",
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {"id": "shots-user", "email": "person@example.test", "name": "Person", "image": null},
            "accountUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
            "sessionId": "live-session",
            "expiresAt": (Utc::now() + chrono::Duration::hours(1)).to_rfc3339(),
            "workspaces": [{
                "organizationId": "shots-team",
                "workspaceId": "db2ddcf4-8e8e-45a7-b5b2-97b5fa0a0737",
                "ownerUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
                "owner": owner, "members": [owner],
                "name": "Team", "role": "owner", "permissions": ["workspace:read"],
                "features": {"workspace:paid": true}
            }]
        });
        Mock::given(method("GET"))
            .and(path("/api/founder-hub/session"))
            .and(header("authorization", "Bearer native-token"))
            .and(header(
                "x-shots-founder-hub-service",
                "test-shots-service-token-thirty-two-bytes",
            ))
            .respond_with(ResponseTemplate::new(200).set_body_json(body.clone()))
            .mount(&server)
            .await;
        let claims = auth.verify_token("native-token").await.ok().unwrap();
        assert_eq!(claims.sub, "dd26c713-2b48-4a8a-b3aa-91af23298eed");
        assert!(claims.is_pro());
        let session = auth
            .shots()
            .unwrap()
            .session("native-token")
            .await
            .ok()
            .unwrap();
        assert_eq!(session.access_token(), "native-token");
        assert!(!session.allows("db2ddcf4-8e8e-45a7-b5b2-97b5fa0a0737", "artifact:edit"));
        assert!(session.allows("db2ddcf4-8e8e-45a7-b5b2-97b5fa0a0737", "workspace:read"));
        assert!(
            auth.shots()
                .unwrap()
                .authenticate("native-token")
                .await
                .is_err()
        );
        server.reset().await;
        Mock::given(method("GET"))
            .and(path("/api/founder-hub/session"))
            .respond_with(ResponseTemplate::new(401))
            .mount(&server)
            .await;
        assert!(auth.verify_token("native-token").await.is_err());
        server.reset().await;
        Mock::given(method("GET"))
            .and(path("/api/founder-hub/session"))
            .respond_with(ResponseTemplate::new(503))
            .mount(&server)
            .await;
        assert!(auth.verify_token("native-token").await.is_err());
    }

    #[tokio::test]
    async fn forward_sends_only_its_own_credentials_and_honours_the_timeout() {
        let server = MockServer::start().await;
        Mock::given(path("/api/founder-hub/voice/notes"))
            .respond_with(ResponseTemplate::new(200))
            .mount(&server)
            .await;
        Mock::given(path("/api/founder-hub/voice/slow"))
            .respond_with(ResponseTemplate::new(200).set_delay(Duration::from_millis(500)))
            .mount(&server)
            .await;
        let shots =
            ShotsAuth::new(&server.uri(), "test-shots-service-token-thirty-two-bytes").unwrap();
        let mut headers = reqwest::header::HeaderMap::new();
        headers.insert("authorization", "Bearer forged".parse().unwrap());
        headers.insert("x-shots-founder-hub-service", "forged".parse().unwrap());
        headers.insert("x-shots-organization-id", "org-1".parse().unwrap());
        let response = shots
            .forward(
                "native-token",
                "voice/notes",
                None,
                reqwest::Method::POST,
                headers,
                b"{}".to_vec(),
                Duration::from_secs(5),
            )
            .await
            .unwrap();
        assert_eq!(response.status(), 200);
        let received = server.received_requests().await.unwrap();
        let values = |name: &str| -> Vec<String> {
            received[0]
                .headers
                .get_all(name)
                .iter()
                .map(|value| value.to_str().unwrap().to_owned())
                .collect()
        };
        assert_eq!(values("authorization"), ["Bearer native-token"]);
        assert_eq!(
            values("x-shots-founder-hub-service"),
            ["test-shots-service-token-thirty-two-bytes"]
        );
        assert_eq!(values("x-shots-organization-id"), ["org-1"]);
        let forward = |timeout| {
            shots.forward(
                "native-token",
                "voice/slow",
                None,
                reqwest::Method::GET,
                reqwest::header::HeaderMap::new(),
                Vec::new(),
                timeout,
            )
        };
        assert!(
            forward(Duration::from_millis(100))
                .await
                .unwrap_err()
                .is_timeout()
        );
        assert!(forward(Duration::from_secs(5)).await.is_ok());
    }

    #[test]
    fn shots_credentials_are_only_sent_to_a_configured_secure_origin() {
        assert!(ShotsAuth::new("https://shots.example.com", "short").is_err());
        for origin in [
            "http://example.com",
            "https://user:password@example.com",
            "https://example.com/path",
            "https://example.com?other=1",
        ] {
            assert!(ShotsAuth::new(origin, "test-shots-service-token-thirty-two-bytes").is_err());
        }
        assert!(
            ShotsAuth::new(
                "https://shots.example.com",
                "test-shots-service-token-thirty-two-bytes"
            )
            .is_ok()
        );
        assert!(
            ShotsAuth::new(
                "http://127.0.0.1:3009",
                "test-shots-service-token-thirty-two-bytes"
            )
            .is_ok()
        );
    }

    #[tokio::test]
    async fn founder_hub_pro_feature_grants_pro_claims_and_consume_credits_maps_status() {
        let server = MockServer::start().await;
        let shots =
            ShotsAuth::new(&server.uri(), "test-shots-service-token-thirty-two-bytes").unwrap();
        let workspace_id =
            Uuid::parse_str("db2ddcf4-8e8e-45a7-b5b2-97b5fa0a0737").expect("valid uuid");
        let owner = serde_json::json!({
            "emailVerified": true,
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {"id": "shots-user", "email": "founder@example.test", "name": "Founder", "image": null},
            "accountUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
            "role": "owner", "permissions": ["workspace:read"]
        });
        let session_body = serde_json::json!({
            "emailVerified": true,
            "revision": "1",
            "createdAt": "2026-01-01T00:00:00Z",
            "user": {"id": "shots-user", "email": "founder@example.test", "name": "Founder", "image": null},
            "accountUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
            "sessionId": "founder-session",
            "expiresAt": (Utc::now() + chrono::Duration::hours(1)).to_rfc3339(),
            "workspaces": [{
                "organizationId": "org-founder",
                "workspaceId": workspace_id.to_string(),
                "ownerUserId": "dd26c713-2b48-4a8a-b3aa-91af23298eed",
                "owner": owner, "members": [owner],
                "name": "Solo", "role": "owner", "permissions": ["workspace:read"],
                "features": {"founder_hub:pro": true}
            }]
        });
        Mock::given(method("GET"))
            .and(path("/api/founder-hub/session"))
            .respond_with(ResponseTemplate::new(200).set_body_json(session_body))
            .mount(&server)
            .await;
        let session = shots.session("founder-token").await.unwrap();
        assert!(session.claims().is_pro());

        // Credits out of bounds (0 or > 10_000) fail locally before hitting network.
        assert!(
            shots
                .consume_credits("founder-token", workspace_id, 0, CreditAction::Llm)
                .await
                .is_err()
        );
        assert!(
            shots
                .consume_credits("founder-token", workspace_id, 10_001, CreditAction::Llm)
                .await
                .is_err()
        );

        Mock::given(method("POST"))
            .and(path("/api/founder-hub/credits/consume"))
            .and(header("x-shots-organization-id", workspace_id.to_string()))
            .and(wiremock::matchers::body_json(serde_json::json!({
                "credits": 2,
                "action": "llm"
            })))
            .respond_with(
                ResponseTemplate::new(200)
                    .set_body_json(serde_json::json!({"consumed": 2, "remaining": 298})),
            )
            .mount(&server)
            .await;
        assert!(
            shots
                .consume_credits("founder-token", workspace_id, 2, CreditAction::Llm)
                .await
                .unwrap()
        );

        server.reset().await;
        Mock::given(method("POST"))
            .and(path("/api/founder-hub/credits/consume"))
            .respond_with(ResponseTemplate::new(429))
            .mount(&server)
            .await;
        assert!(
            !shots
                .consume_credits("founder-token", workspace_id, 2, CreditAction::Stt)
                .await
                .unwrap()
        );

        server.reset().await;
        Mock::given(method("POST"))
            .and(path("/api/founder-hub/credits/consume"))
            .respond_with(ResponseTemplate::new(400))
            .mount(&server)
            .await;
        assert!(
            shots
                .consume_credits("founder-token", workspace_id, 2, CreditAction::Research)
                .await
                .is_err()
        );

        server.reset().await;
        Mock::given(method("POST"))
            .and(path("/api/founder-hub/credits/consume"))
            .respond_with(ResponseTemplate::new(401))
            .mount(&server)
            .await;
        assert!(
            shots
                .consume_credits("founder-token", workspace_id, 2, CreditAction::Diarization)
                .await
                .is_err()
        );
    }

    #[test]
    fn session_cache_eviction_records_tombstone_and_keys_by_hash() {
        let shots = ShotsAuth::new(
            "http://127.0.0.1:3009",
            "test-shots-service-token-thirty-two-bytes",
        )
        .unwrap();
        let token = "secret-bearer-token-value";
        let key = token_key(token);
        assert_ne!(key.as_slice(), token.as_bytes());
        shots.evict_cached_session(token);
        let guard = shots.session_cache.read().unwrap();
        assert!(guard.entries.is_empty());
        assert!(guard.revoked.contains_key(&key));
    }

    #[tokio::test]
    async fn authenticate_live_bypasses_cache_and_evicts_on_failure() {
        let server = MockServer::start().await;
        let shots =
            ShotsAuth::new(&server.uri(), "test-shots-service-token-thirty-two-bytes").unwrap();
        let token = "live-revalidation-token";
        let key = token_key(token);
        let session = ShotsSession {
            email_verified: true,
            revision: "1".to_owned(),
            created_at: Utc::now(),
            user: ShotsUser {
                id: "shots-user".to_owned(),
                email: "founder@example.test".to_owned(),
                name: "Founder".to_owned(),
                image: None,
            },
            account_user_id: Uuid::parse_str("dd26c713-2b48-4a8a-b3aa-91af23298eed")
                .expect("valid uuid"),
            session_id: "sess-1".to_owned(),
            expires_at: Utc::now() + chrono::Duration::hours(1),
            workspaces: Vec::new(),
            access_token: token.to_owned(),
        };

        // 1. Uncached 401 must NOT pollute `revoked` (prevents OAuth-probe / burst tombstone flooding).
        Mock::given(method("GET"))
            .and(path("/api/founder-hub/session"))
            .respond_with(ResponseTemplate::new(401))
            .mount(&server)
            .await;
        assert!(matches!(
            shots.authenticate_live("never-cached-token").await,
            Err(Error::InvalidToken)
        ));
        {
            let guard = shots.session_cache.read().unwrap();
            assert!(guard.revoked.is_empty());
        }

        // 2. Cached 503 clears positive entry without inserting a revocation tombstone.
        {
            let mut guard = shots.session_cache.write().unwrap();
            guard.entries.insert(
                key,
                (
                    Instant::now() + SESSION_CACHE_TTL,
                    Arc::new(session.clone()),
                ),
            );
        }
        server.reset().await;
        Mock::given(method("GET"))
            .and(path("/api/founder-hub/session"))
            .respond_with(ResponseTemplate::new(503))
            .mount(&server)
            .await;
        assert!(matches!(
            shots.authenticate_live(token).await,
            Err(Error::AuthorityUnavailable)
        ));
        {
            let guard = shots.session_cache.read().unwrap();
            assert!(!guard.entries.contains_key(&key));
            assert!(!guard.revoked.contains_key(&key));
        }

        // 3. Cached 200 when authority projection is unavailable clears positive entry without tombstone.
        {
            let mut guard = shots.session_cache.write().unwrap();
            guard.entries.insert(
                key,
                (
                    Instant::now() + SESSION_CACHE_TTL,
                    Arc::new(session.clone()),
                ),
            );
        }
        server.reset().await;
        Mock::given(method("GET"))
            .and(path("/api/founder-hub/session"))
            .respond_with(ResponseTemplate::new(200).set_body_json(&session))
            .mount(&server)
            .await;
        assert!(matches!(
            shots.authenticate_live(token).await,
            Err(Error::AuthorityUnavailable)
        ));
        {
            let guard = shots.session_cache.read().unwrap();
            assert!(!guard.entries.contains_key(&key));
            assert!(!guard.revoked.contains_key(&key));
        }

        // 4. Cached 200 refresh updates rotated session_id / revision in place for cached callers.
        {
            let mut guard = shots.session_cache.write().unwrap();
            guard.entries.insert(
                key,
                (
                    Instant::now() + SESSION_CACHE_TTL,
                    Arc::new(session.clone()),
                ),
            );
        }
        let mut rotated = session.clone();
        rotated.session_id = "sess-2".to_owned();
        rotated.revision = "2".to_owned();
        shots.refresh_cached_entry_if_present(token, &rotated, Instant::now());
        {
            let guard = shots.session_cache.read().unwrap();
            let cached = guard.entries.get(&key).expect("updated entry");
            assert_eq!(cached.1.session_id, "sess-2");
            assert_eq!(cached.1.revision, "2");
        }

        // 5. Cached 401 clears entry AND records a revocation tombstone.
        server.reset().await;
        Mock::given(method("GET"))
            .and(path("/api/founder-hub/session"))
            .respond_with(ResponseTemplate::new(401))
            .mount(&server)
            .await;
        assert!(matches!(
            shots.authenticate_live(token).await,
            Err(Error::InvalidToken)
        ));
        {
            let guard = shots.session_cache.read().unwrap();
            assert!(!guard.entries.contains_key(&key));
            assert!(guard.revoked.contains_key(&key));
        }

        // 6. Saturating `revoked` fails closed: clears entries and sets `revoked_all_before`.
        {
            let mut guard = shots.session_cache.write().unwrap();
            let future = Instant::now() + REVOCATION_TOMBSTONE_TTL;
            for i in 0..SESSION_CACHE_MAX_ENTRIES {
                guard
                    .revoked
                    .insert(token_key(&format!("revoked-{i}")), future);
            }
            guard.entries.insert(
                token_key("other-active"),
                (Instant::now() + SESSION_CACHE_TTL, Arc::new(session)),
            );
        }
        shots.evict_cached_session("overflow-logout");
        {
            let guard = shots.session_cache.read().unwrap();
            assert!(guard.entries.is_empty());
            assert!(guard.revoked_all_before.is_some());
        }
    }
}
