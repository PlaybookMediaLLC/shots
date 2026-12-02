use std::collections::HashMap;
use std::ops::Deref;
use std::sync::{Arc, Mutex, Weak};

use tokio::sync::Semaphore;

use crate::config::{ReplicaConfig, SyncConfig};
use crate::live_docs::LiveDocs;

const UPSTREAM_REQUEST_TIMEOUT: std::time::Duration = std::time::Duration::from_secs(10);
const ATTACHMENT_VERIFICATION_CONCURRENCY: usize = 1;
const WITNESS_WRITE_CONCURRENCY: usize = 4;
const WITNESS_WRITE_INTERVAL: std::time::Duration = std::time::Duration::from_secs(1);

type WitnessWorkspaces = Arc<Mutex<HashMap<String, (bool, std::time::Instant)>>>;

#[derive(Clone)]
pub(crate) struct WitnessWrites {
    slots: Arc<Semaphore>,
    workspaces: WitnessWorkspaces,
}

impl Default for WitnessWrites {
    fn default() -> Self {
        Self {
            slots: Arc::new(Semaphore::new(WITNESS_WRITE_CONCURRENCY)),
            workspaces: Arc::default(),
        }
    }
}

impl WitnessWrites {
    pub(crate) fn try_acquire(&self, workspace_id: &str) -> Option<WitnessWritePermit> {
        let slot = Arc::clone(&self.slots).try_acquire_owned().ok()?;
        let now = std::time::Instant::now();
        let mut workspaces = self.workspaces.lock().unwrap();
        workspaces.retain(|_, (active, deadline)| *active || *deadline > now);
        if workspaces.contains_key(workspace_id) {
            return None;
        }
        workspaces.insert(
            workspace_id.to_string(),
            (true, now + WITNESS_WRITE_INTERVAL),
        );
        Some(WitnessWritePermit {
            _slot: slot,
            workspaces: Arc::clone(&self.workspaces),
            workspace_id: workspace_id.to_string(),
        })
    }
}

pub(crate) struct WitnessWritePermit {
    _slot: tokio::sync::OwnedSemaphorePermit,
    workspaces: WitnessWorkspaces,
    workspace_id: String,
}

impl Drop for WitnessWritePermit {
    fn drop(&mut self) {
        if let Some((active, _)) = self.workspaces.lock().unwrap().get_mut(&self.workspace_id) {
            *active = false;
        }
    }
}

/// Instance-local wake channels for witness long-polls. Publishes on this
/// instance wake waiters immediately; cross-instance publishes are covered by
/// the long-poll's periodic storage recheck.
#[derive(Clone, Default)]
pub struct WitnessWakes {
    inner: Arc<Mutex<HashMap<String, Weak<tokio::sync::Notify>>>>,
}

pub(crate) struct WitnessWakeSubscription {
    inner: Arc<Mutex<HashMap<String, Weak<tokio::sync::Notify>>>>,
    workspace_id: String,
    notify: Option<Arc<tokio::sync::Notify>>,
}

impl Deref for WitnessWakeSubscription {
    type Target = tokio::sync::Notify;

    fn deref(&self) -> &Self::Target {
        self.notify
            .as_deref()
            .expect("WitnessWakeSubscription notify is live until drop")
    }
}

impl Drop for WitnessWakeSubscription {
    fn drop(&mut self) {
        let mut map = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        drop(self.notify.take());
        if map
            .get(&self.workspace_id)
            .is_some_and(|existing| existing.strong_count() == 0)
        {
            map.remove(&self.workspace_id);
        }
    }
}

impl WitnessWakes {
    pub(crate) fn subscribe(&self, workspace_id: &str) -> WitnessWakeSubscription {
        let mut map = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        let notify = map
            .get(workspace_id)
            .and_then(Weak::upgrade)
            .unwrap_or_else(|| {
                let fresh = Arc::new(tokio::sync::Notify::new());
                map.insert(workspace_id.to_string(), Arc::downgrade(&fresh));
                fresh
            });
        WitnessWakeSubscription {
            inner: Arc::clone(&self.inner),
            workspace_id: workspace_id.to_string(),
            notify: Some(notify),
        }
    }

    pub(crate) fn notify(&self, workspace_id: &str) {
        let notify = {
            let mut map = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            match map.get(workspace_id) {
                Some(weak) => match weak.upgrade() {
                    Some(notify) => Some(notify),
                    None => {
                        map.remove(workspace_id);
                        None
                    }
                },
                None => None,
            }
        };
        if let Some(notify) = notify {
            notify.notify_waiters();
            if Arc::strong_count(&notify) == 1 {
                let mut map = self.inner.lock().unwrap_or_else(|e| e.into_inner());
                drop(notify);
                if map
                    .get(workspace_id)
                    .is_some_and(|existing| existing.strong_count() == 0)
                {
                    map.remove(workspace_id);
                }
            }
        }
    }
}

#[derive(Clone)]
pub struct ReplicaState {
    pub(crate) config: ReplicaConfig,
    pub(crate) client: reqwest::Client,
    pub(crate) witness_wakes: WitnessWakes,
    pub(crate) witness_writes: WitnessWrites,
    pub(crate) shots: Option<anlg_api_auth::ShotsAuth>,
}

impl ReplicaState {
    pub fn new(config: ReplicaConfig) -> Self {
        let client = reqwest::Client::builder()
            .timeout(UPSTREAM_REQUEST_TIMEOUT)
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .expect("encrypted replica HTTP client must build");

        Self {
            config,
            client,
            witness_wakes: WitnessWakes::default(),
            witness_writes: WitnessWrites::default(),
            shots: None,
        }
    }

    pub(crate) async fn rpc<T: serde::de::DeserializeOwned>(
        &self,
        principal: &anlg_cloud_db::Principal,
        function: &str,
        request: &impl serde::Serialize,
    ) -> std::result::Result<T, anlg_cloud_db::Error> {
        tokio::time::timeout(
            std::time::Duration::from_secs(5),
            self.config.database.rpc(principal, function, request),
        )
        .await
        .map_err(|_| anlg_cloud_db::Error::InvalidResponse)?
    }

    pub fn with_shots(mut self, shots: Option<anlg_api_auth::ShotsAuth>) -> Self {
        self.shots = shots;
        self
    }
}

#[derive(Clone)]
pub struct AppState {
    pub config: SyncConfig,
    pub(crate) replica: ReplicaState,
    pub client: reqwest::Client,
    pub storage: anlg_r2_storage::Storage,
    pub attachment_verification_slots: Arc<Semaphore>,
    pub(crate) live_docs: LiveDocs,
}

impl AppState {
    pub fn new(config: SyncConfig) -> Self {
        let replica = ReplicaState::new(config.replica_config());
        let client = replica.client.clone();
        let storage = config.storage.clone();

        Self {
            config,
            replica,
            client,
            storage,
            attachment_verification_slots: Arc::new(Semaphore::new(
                ATTACHMENT_VERIFICATION_CONCURRENCY,
            )),
            live_docs: LiveDocs::default(),
        }
    }

    pub fn with_shots(mut self, shots: Option<anlg_api_auth::ShotsAuth>) -> Self {
        self.replica.shots = shots;
        self
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn witness_wakes_evicts_workspace_when_last_subscriber_drops() {
        let wakes = WitnessWakes::default();
        let sub1 = wakes.subscribe("ws-1");
        let sub2 = wakes.subscribe("ws-1");
        assert_eq!(wakes.inner.lock().unwrap().len(), 1);

        {
            let notified = sub1.notified();
            tokio::pin!(notified);
            notified.as_mut().enable();
            wakes.notify("ws-1");
            notified.await;
        }

        drop(sub1);
        assert_eq!(wakes.inner.lock().unwrap().len(), 1);

        drop(sub2);
        assert_eq!(wakes.inner.lock().unwrap().len(), 0);

        // Re-subscribing after full eviction works and wakes cleanly.
        let sub3 = wakes.subscribe("ws-1");
        {
            let notified = sub3.notified();
            tokio::pin!(notified);
            notified.as_mut().enable();
            wakes.notify("ws-1");
            notified.await;
        }
        drop(sub3);
        assert_eq!(wakes.inner.lock().unwrap().len(), 0);
    }
}
