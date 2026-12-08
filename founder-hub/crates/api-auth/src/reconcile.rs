use std::collections::HashMap;
use std::time::Duration;

use anlg_cloud_db::{Database, Principal};
use serde::Deserialize;
use uuid::Uuid;

use crate::ShotsAuth;

const DEFAULT_POLL_INTERVAL: Duration = Duration::from_secs(30);
const FULL_REFRESH_INTERVAL: Duration = Duration::from_secs(24 * 60 * 60);
const FULL_REFRESH_RETRY_BACKOFF: Duration = Duration::from_secs(60 * 60);
const MAX_CHANGE_PAGES_PER_TICK: usize = 10;
const MAX_REFRESH_PAGES: usize = 500;
const CHANGE_PAGE_SIZE: usize = 500;

#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ChangeEntry {
    pub seq: i64,
    pub kind: String,
    pub id: Uuid,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ChangesPage {
    pub changes: Vec<ChangeEntry>,
    pub next_cursor: i64,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct WorkspacesPage {
    pub workspaces: Vec<Uuid>,
    #[serde(default)]
    pub next_cursor: Option<String>,
}

/// Deduplicate multiple updates to the same `(kind, id)` within a change-feed page,
/// retaining the highest `seq` for each entity and returning entries sorted by ascending `seq`.
pub(crate) fn deduplicate_changes(entries: &[ChangeEntry]) -> Vec<(&str, Uuid, i64)> {
    let mut latest_by_entity: HashMap<(&str, Uuid), i64> = HashMap::new();
    for entry in entries {
        let key = (entry.kind.as_str(), entry.id);
        latest_by_entity
            .entry(key)
            .and_modify(|seq| {
                if entry.seq > *seq {
                    *seq = entry.seq;
                }
            })
            .or_insert(entry.seq);
    }
    let mut ordered: Vec<(&str, Uuid, i64)> = latest_by_entity
        .into_iter()
        .map(|((kind, id), seq)| (kind, id, seq))
        .collect();
    ordered.sort_by_key(|(_, _, seq)| *seq);
    ordered
}

/// Separate-DB Phase 3 background reconciler polling Shots' internal change feed
/// every 30 seconds and running an independent nightly full workspace refresh so
/// Hub's mirror stays synchronized even when users are offline without ever
/// starving the 30-second change feed.
#[derive(Clone)]
pub struct ShotsReconciler {
    shots: ShotsAuth,
    database: Database,
    poll_interval: Duration,
}

impl ShotsReconciler {
    pub fn new(shots: ShotsAuth, database: Database) -> Self {
        Self {
            shots,
            database,
            poll_interval: DEFAULT_POLL_INTERVAL,
        }
    }

    pub async fn run(self, shutdown: tokio_util::sync::CancellationToken) {
        let refresh_reconciler = self.clone();
        let refresh_shutdown = shutdown.clone();
        let refresh_handle = tokio::spawn(async move {
            refresh_reconciler
                .run_nightly_refresh_loop(refresh_shutdown)
                .await;
        });

        let mut poll = tokio::time::interval(self.poll_interval);
        poll.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
        loop {
            tokio::select! {
                _ = shutdown.cancelled() => break,
                _ = poll.tick() => {
                    if let Err(error) = self.reconcile_changes_batch(&shutdown).await {
                        tracing::warn!(%error, "Shots change-feed reconciliation pass failed");
                    }
                }
            }
        }

        let _ = refresh_handle.await;
    }

    async fn run_nightly_refresh_loop(self, shutdown: tokio_util::sync::CancellationToken) {
        let mut next_delay = FULL_REFRESH_INTERVAL;
        loop {
            tokio::select! {
                _ = shutdown.cancelled() => break,
                _ = tokio::time::sleep(next_delay) => {
                    if shutdown.is_cancelled() {
                        break;
                    }
                    match self.refresh_all_workspaces(&shutdown).await {
                        Ok((succeeded, failed)) => {
                            if failed > 0 {
                                tracing::warn!(succeeded, failed, "Shots nightly workspace refresh completed with partial failures");
                            }
                            next_delay = FULL_REFRESH_INTERVAL;
                        }
                        Err(error) => {
                            tracing::warn!(%error, "Shots nightly workspace refresh failed; backing off");
                            next_delay = FULL_REFRESH_RETRY_BACKOFF;
                        }
                    }
                }
            }
        }
    }

    async fn reconcile_changes_batch(
        &self,
        shutdown: &tokio_util::sync::CancellationToken,
    ) -> Result<usize, String> {
        let mut total = 0usize;
        for _ in 0..MAX_CHANGE_PAGES_PER_TICK {
            if shutdown.is_cancelled() {
                break;
            }
            let fetched = self.reconcile_changes_once(shutdown).await?;
            total += fetched;
            if fetched < CHANGE_PAGE_SIZE {
                break;
            }
        }
        Ok(total)
    }

    pub async fn reconcile_changes_once(
        &self,
        shutdown: &tokio_util::sync::CancellationToken,
    ) -> Result<usize, String> {
        let cursor = self.load_cursor().await?;
        let page = self
            .shots
            .internal_changes(cursor, CHANGE_PAGE_SIZE)
            .await?;
        let fetched = page.changes.len();
        if fetched == 0 {
            return Ok(0);
        }

        for (kind, id, seq) in deduplicate_changes(&page.changes) {
            if shutdown.is_cancelled() {
                break;
            }
            match kind {
                "account" => match self.shots.internal_account_snapshot(id).await? {
                    Some(snapshot) => self.project_account(&snapshot, seq).await?,
                    None => {
                        tracing::info!(%id, seq, "Skipping 404 account snapshot and advancing cursor");
                        self.advance_cursor(seq).await?;
                    }
                },
                "workspace" => match self.shots.internal_workspace_snapshot(id).await? {
                    Some(snapshot) => self.project_workspace(&snapshot, seq).await?,
                    None => {
                        tracing::info!(%id, seq, "Skipping 404 workspace snapshot and advancing cursor");
                        self.advance_cursor(seq).await?;
                    }
                },
                other => {
                    return Err(format!("unknown change-feed kind: {other}"));
                }
            }
        }
        Ok(fetched)
    }

    async fn refresh_all_workspaces(
        &self,
        shutdown: &tokio_util::sync::CancellationToken,
    ) -> Result<(usize, usize), String> {
        let mut cursor: Option<String> = None;
        let mut succeeded = 0usize;
        let mut failed = 0usize;
        for _ in 0..MAX_REFRESH_PAGES {
            if shutdown.is_cancelled() {
                break;
            }
            let page: WorkspacesPage = self
                .shots
                .internal_workspaces_page(cursor.as_deref(), 200)
                .await?;
            for workspace_id in &page.workspaces {
                if shutdown.is_cancelled() {
                    return Ok((succeeded, failed));
                }
                match self.shots.internal_workspace_snapshot(*workspace_id).await {
                    Ok(Some(snapshot)) => match self.project_workspace(&snapshot, 0).await {
                        Ok(()) => succeeded += 1,
                        Err(error) => {
                            failed += 1;
                            tracing::warn!(%workspace_id, %error, "Failed projecting workspace during nightly refresh");
                        }
                    },
                    Ok(None) => {
                        tracing::info!(%workspace_id, "Workspace snapshot returned 404 during nightly refresh; skipping");
                    }
                    Err(error) => {
                        failed += 1;
                        tracing::warn!(%workspace_id, %error, "Failed fetching workspace snapshot during nightly refresh");
                    }
                }
            }
            match page.next_cursor {
                Some(next) if !next.is_empty() && cursor.as_deref() != Some(next.as_str()) => {
                    cursor = Some(next);
                }
                _ => break,
            }
        }
        Ok((succeeded, failed))
    }

    async fn load_cursor(&self) -> Result<i64, String> {
        let value: serde_json::Value = self
            .database
            .rpc(
                &Principal::Service,
                "get_shots_sync_cursor",
                &serde_json::json!({}),
            )
            .await
            .map_err(|e| e.to_string())?;
        value
            .as_i64()
            .ok_or_else(|| "invalid sync cursor returned by database".to_string())
    }

    async fn advance_cursor(&self, seq: i64) -> Result<(), String> {
        self.database
            .rpc::<serde_json::Value>(
                &Principal::Service,
                "advance_shots_sync_cursor",
                &serde_json::json!({ "p_cursor": seq }),
            )
            .await
            .map(|_| ())
            .map_err(|e| e.to_string())
    }

    async fn project_account(&self, snapshot: &serde_json::Value, seq: i64) -> Result<(), String> {
        self.database
            .rpc::<serde_json::Value>(
                &Principal::Service,
                "project_shots_account",
                &serde_json::json!({
                    "p_snapshot": snapshot,
                    "p_cursor": seq,
                }),
            )
            .await
            .map(|_| ())
            .map_err(|e| e.to_string())
    }

    async fn project_workspace(
        &self,
        snapshot: &serde_json::Value,
        seq: i64,
    ) -> Result<(), String> {
        self.database
            .rpc::<serde_json::Value>(
                &Principal::Service,
                "project_shots_workspace",
                &serde_json::json!({
                    "p_snapshot": snapshot,
                    "p_cursor": if seq > 0 { Some(seq) } else { None::<i64> },
                }),
            )
            .await
            .map(|_| ())
            .map_err(|e| e.to_string())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn deduplicate_changes_keeps_highest_seq_per_entity_in_ascending_order() {
        let ws_a = Uuid::from_u128(1);
        let ws_b = Uuid::from_u128(2);
        let acct_a = Uuid::from_u128(3);
        let entries = vec![
            ChangeEntry {
                seq: 10,
                kind: "workspace".to_string(),
                id: ws_a,
            },
            ChangeEntry {
                seq: 11,
                kind: "account".to_string(),
                id: acct_a,
            },
            ChangeEntry {
                seq: 12,
                kind: "workspace".to_string(),
                id: ws_b,
            },
            ChangeEntry {
                seq: 15,
                kind: "workspace".to_string(),
                id: ws_a,
            },
            ChangeEntry {
                seq: 13,
                kind: "workspace".to_string(),
                id: ws_a,
            },
        ];

        let deduped = deduplicate_changes(&entries);
        assert_eq!(
            deduped,
            vec![
                ("account", acct_a, 11),
                ("workspace", ws_b, 12),
                ("workspace", ws_a, 15),
            ]
        );
    }

    #[test]
    fn deduplicate_changes_keeps_distinct_kinds_with_same_uuid_separate() {
        let shared = Uuid::from_u128(42);
        let entries = vec![
            ChangeEntry {
                seq: 2,
                kind: "account".to_string(),
                id: shared,
            },
            ChangeEntry {
                seq: 5,
                kind: "workspace".to_string(),
                id: shared,
            },
        ];

        assert_eq!(
            deduplicate_changes(&entries),
            vec![("account", shared, 2), ("workspace", shared, 5)]
        );
    }
}
