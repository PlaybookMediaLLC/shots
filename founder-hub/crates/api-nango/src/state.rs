use std::sync::Arc;
use std::time::Duration;

use anlg_nango::NangoClient;
use tokio::sync::Semaphore;

use crate::config::{NangoConfig, build_nango_client};
use crate::routes::webhook::ForwardHandlerRegistry;
use crate::store::ConnectionStore;

const MAX_CONCURRENT_WEBHOOK_TASKS: usize = 32;

#[derive(Clone)]
pub(crate) struct AppState {
    pub(crate) config: NangoConfig,
    pub(crate) nango: NangoClient,
    pub(crate) http: reqwest::Client,
    pub(crate) store: ConnectionStore,
    pub(crate) forward_handlers: ForwardHandlerRegistry,
    pub(crate) webhook_tasks: Arc<Semaphore>,
}

impl AppState {
    pub(crate) fn new(config: NangoConfig) -> Self {
        Self::with_forward_handlers(config, ForwardHandlerRegistry::new())
    }

    pub(crate) fn with_forward_handlers(
        config: NangoConfig,
        forward_handlers: ForwardHandlerRegistry,
    ) -> Self {
        let nango = build_nango_client(&config).expect("failed to build NangoClient");
        let http = reqwest::Client::builder()
            .connect_timeout(Duration::from_secs(10))
            .timeout(Duration::from_secs(30))
            .pool_idle_timeout(Duration::from_secs(90))
            .build()
            .expect("failed to build api-nango HTTP client");

        let store = ConnectionStore::new(config.database.clone());

        Self {
            config,
            nango,
            http,
            store,
            forward_handlers,
            webhook_tasks: Arc::new(Semaphore::new(MAX_CONCURRENT_WEBHOOK_TASKS)),
        }
    }
}
