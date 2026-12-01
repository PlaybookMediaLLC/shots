use std::collections::HashMap;
use std::sync::Arc;

use tokio::sync::broadcast;

use crate::{TableChange, TableChangeKind};

#[derive(Debug)]
pub(crate) struct HookState {
    pending: std::sync::Mutex<HashMap<String, TableChangeKind>>,
    tx: broadcast::Sender<TableChange>,
    change_tracker: Arc<ChangeTracker>,
}

impl HookState {
    pub(crate) fn new(
        tx: broadcast::Sender<TableChange>,
        change_tracker: Arc<ChangeTracker>,
    ) -> Self {
        Self {
            pending: std::sync::Mutex::new(HashMap::new()),
            tx,
            change_tracker,
        }
    }

    pub(crate) fn record(&self, table: &str, kind: TableChangeKind) {
        self.pending.lock().unwrap().insert(table.to_string(), kind);
    }

    pub(crate) fn flush(&self) {
        let pending = std::mem::take(&mut *self.pending.lock().unwrap());
        if pending.is_empty() {
            return;
        }

        let seq = self.change_tracker.record_committed(&pending);
        for (table, kind) in pending {
            let _ = self.tx.send(TableChange { table, kind, seq });
        }
    }

    pub(crate) fn clear(&self) {
        self.pending.lock().unwrap().clear();
    }
}

#[derive(Debug, Default)]
struct TrackerState {
    current_seq: u64,
    latest_by_table: HashMap<String, u64>,
}

#[derive(Debug, Default)]
pub(crate) struct ChangeTracker {
    state: std::sync::Mutex<TrackerState>,
}

impl ChangeTracker {
    pub(crate) fn current_seq(&self) -> u64 {
        self.state.lock().unwrap().current_seq
    }

    pub(crate) fn latest_table_seq(&self, table: &str) -> Option<u64> {
        self.state
            .lock()
            .unwrap()
            .latest_by_table
            .get(table)
            .copied()
    }

    pub(crate) fn snapshot_latest_seq<'a>(
        &self,
        tables: impl IntoIterator<Item = &'a str>,
    ) -> (u64, Option<u64>) {
        let state = self.state.lock().unwrap();
        let mut latest = None;
        for table in tables {
            if let Some(&seq) = state.latest_by_table.get(table) {
                latest = Some(latest.unwrap_or(seq).max(seq));
            }
        }
        (state.current_seq, latest)
    }

    fn record_committed(&self, pending: &HashMap<String, TableChangeKind>) -> u64 {
        let mut state = self.state.lock().unwrap();
        state.current_seq += 1;
        let seq = state.current_seq;
        for table in pending.keys() {
            state.latest_by_table.insert(table.clone(), seq);
        }
        seq
    }
}
