use std::{sync::Arc, time::Duration};

use futures_util::TryStreamExt;
use sea_orm::StreamTrait;
use sea_orm::{
    ConnectOptions, ConnectionTrait, DatabaseConnection, DatabaseTransaction, DbBackend, DbErr,
    Statement, TransactionTrait,
};
use serde::{Deserialize, Serialize, de::DeserializeOwned};
use serde_json::{Value, json};
use tokio::sync::OnceCell;

pub mod entities;
pub mod migrations;

#[derive(Debug, thiserror::Error)]
pub enum Error {
    #[error("database configuration is invalid")]
    Configuration,
    #[error("database operation failed ({code})")]
    Database {
        code: String,
        reason: Option<&'static str>,
    },
    #[error("invalid database operation")]
    InvalidOperation,
    #[error("database response did not match the expected contract")]
    InvalidResponse,
    #[error("database response exceeded the requested size limit")]
    ResponseTooLarge,
}

impl From<DbErr> for Error {
    fn from(error: DbErr) -> Self {
        // Database errors can include row contents; expose only the SQLSTATE.
        let database_error = match &error {
            DbErr::Exec(sea_orm::RuntimeErr::SqlxError(error))
            | DbErr::Query(sea_orm::RuntimeErr::SqlxError(error)) => error.as_database_error(),
            _ => None,
        };
        let code = database_error
            .and_then(|error| error.code())
            .map(|code| code.into_owned())
            .unwrap_or_else(|| "database_error".into());
        let reason = database_error.and_then(|error| match error.message() {
            "Shots snapshot permission required" => Some("permission_denied"),
            "hyprnote pro entitlement required" => Some("subscription_required"),
            "cloud API not enabled" => Some("cloud_api_not_enabled"),
            value if value.starts_with("invalid cloud API") => Some("invalid_cloud_api_request"),
            _ => None,
        });
        Self::Database { code, reason }
    }
}

#[derive(Clone)]
pub struct Database {
    url: Arc<str>,
    connection: Arc<OnceCell<DatabaseConnection>>,
}

#[derive(Clone, Debug)]
pub enum Principal {
    Service,
    Anonymous,
    User {
        user_id: uuid::Uuid,
        session_id: String,
        revision: String,
        email: String,
        entitlements: Vec<String>,
    },
}

impl Principal {
    fn role(&self) -> &'static str {
        match self {
            Self::Service => "cloud_service",
            Self::Anonymous => "cloud_anonymous",
            Self::User { .. } => "cloud_member",
        }
    }

    fn claims(&self) -> Value {
        match self {
            Self::User {
                user_id,
                session_id,
                revision,
                email,
                entitlements,
            } => json!({
                "sub": user_id, "role": "cloud_member", "email": email,
                "shots_session_id": session_id, "shots_revision": revision,
                "entitlements": entitlements, "app_metadata": { "provider": "shots" },
            }),
            _ => json!({ "role": self.role() }),
        }
    }
}

#[derive(Deserialize)]
struct Function {
    names: Vec<String>,
    types: Vec<String>,
    required: usize,
    set: bool,
    table: bool,
}

const DEFAULT_MAX_CONNECTIONS: u32 = 10;
const MIN_MAX_CONNECTIONS: u32 = 1;
const MAX_ALLOWED_CONNECTIONS: u32 = 50;

fn parse_max_connections(raw: Option<&str>) -> u32 {
    raw.and_then(|value| value.trim().parse::<u32>().ok())
        .map(|value| value.clamp(MIN_MAX_CONNECTIONS, MAX_ALLOWED_CONNECTIONS))
        .unwrap_or(DEFAULT_MAX_CONNECTIONS)
}

fn is_transaction_pooler_url(url: &str, pooler_mode: Option<&str>) -> bool {
    if let Some(mode) = pooler_mode.map(str::trim).filter(|mode| !mode.is_empty()) {
        if mode.eq_ignore_ascii_case("transaction") {
            return true;
        }
        if mode.eq_ignore_ascii_case("direct")
            || mode.eq_ignore_ascii_case("none")
            || mode.eq_ignore_ascii_case("off")
        {
            return false;
        }
    }
    let without_fragment = url.split_once('#').map(|(before, _)| before).unwrap_or(url);
    let (base, query) = without_fragment
        .split_once('?')
        .map(|(b, q)| (b, Some(q)))
        .unwrap_or((without_fragment, None));
    let after_scheme = base.split_once("://").map(|(_, rest)| rest).unwrap_or(base);
    let authority = after_scheme.split('/').next().unwrap_or("");
    let host_port = authority
        .rsplit_once('@')
        .map(|(_, hp)| hp)
        .unwrap_or(authority);
    if host_port
        .rsplit_once(':')
        .and_then(|(_, port)| port.parse::<u16>().ok())
        .is_some_and(|port| matches!(port, 6432 | 6543))
    {
        return true;
    }
    query.is_some_and(|q| {
        q.split('&').any(|pair| {
            pair.split_once('=')
                .filter(|(k, _)| *k == "port")
                .and_then(|(_, v)| v.parse::<u16>().ok())
                .is_some_and(|port| matches!(port, 6432 | 6543))
        })
    })
}

fn normalize_connection_url(url: &str, pooler_mode: Option<&str>) -> String {
    if !is_transaction_pooler_url(url, pooler_mode) {
        return url.to_string();
    }
    let (base_and_query, fragment) = match url.split_once('#') {
        Some((before, frag)) => (before, Some(frag)),
        None => (url, None),
    };
    let has_statement_cache = base_and_query.split_once('?').is_some_and(|(_, query)| {
        query.split('&').any(|pair| {
            pair.split_once('=').map(|(k, _)| k).unwrap_or(pair) == "statement-cache-capacity"
        })
    });
    if has_statement_cache {
        return url.to_string();
    }
    let sep = if base_and_query.contains('?') {
        '&'
    } else {
        '?'
    };
    match fragment {
        Some(frag) => format!("{base_and_query}{sep}statement-cache-capacity=0#{frag}"),
        None => format!("{base_and_query}{sep}statement-cache-capacity=0"),
    }
}

fn build_connect_options(
    url: &str,
    max_connections: u32,
    pooler_mode: Option<&str>,
) -> ConnectOptions {
    let pooled = is_transaction_pooler_url(url, pooler_mode);
    let normalized_url = normalize_connection_url(url, pooler_mode);
    let mut options = ConnectOptions::new(normalized_url);
    options
        .max_connections(max_connections)
        .min_connections(0)
        .connect_timeout(Duration::from_secs(10))
        .acquire_timeout(Duration::from_secs(10))
        .idle_timeout(Duration::from_secs(300))
        .sqlx_logging(false);
    if pooled {
        // Managed PgBouncer (e.g. Azure Flexible Server port 6432) rejects
        // sqlx's default `extra_float_digits` startup parameter with 08P01.
        options.map_sqlx_postgres_opts(|pg| pg.extra_float_digits(None));
    }
    options
}

impl Database {
    pub fn new(url: &str) -> Result<Self, Error> {
        if !(url.starts_with("postgres://") || url.starts_with("postgresql://")) {
            return Err(Error::Configuration);
        }
        Ok(Self {
            url: url.into(),
            connection: Arc::default(),
        })
    }

    pub async fn connection(&self) -> Result<&DatabaseConnection, Error> {
        self.connection
            .get_or_try_init(|| async {
                let max_connections = parse_max_connections(
                    std::env::var("DATABASE_MAX_CONNECTIONS").ok().as_deref(),
                );
                let pooler_mode = std::env::var("DATABASE_POOLER_MODE").ok();
                let options =
                    build_connect_options(&self.url, max_connections, pooler_mode.as_deref());
                sea_orm::Database::connect(options)
                    .await
                    .map_err(Error::from)
            })
            .await
    }

    pub async fn transaction(&self, principal: &Principal) -> Result<DatabaseTransaction, Error> {
        let tx = self.connection().await?.begin().await?;
        tx.execute_unprepared(&format!("SET LOCAL ROLE {}; SET LOCAL search_path = founder_hub, extensions; SET LOCAL statement_timeout = '30s'", principal.role())).await?;
        tx.execute_raw(Statement::from_sql_and_values(
            DbBackend::Postgres,
            "SELECT set_config('request.identity', $1, true)",
            [principal.claims().to_string().into()],
        ))
        .await?;
        if matches!(principal, Principal::User { .. }) {
            tx.execute_unprepared("SELECT founder_hub.check_shots_request()")
                .await?;
        }
        Ok(tx)
    }

    pub async fn rpc<T: DeserializeOwned>(
        &self,
        principal: &Principal,
        function: &str,
        body: &(impl Serialize + ?Sized),
    ) -> Result<T, Error> {
        self.rpc_bounded(principal, function, body, 64 * 1024 * 1024)
            .await
    }

    pub async fn rpc_bounded<T: DeserializeOwned>(
        &self,
        principal: &Principal,
        function: &str,
        body: &(impl Serialize + ?Sized),
        max_bytes: usize,
    ) -> Result<T, Error> {
        let body = serde_json::to_value(body).map_err(|_| Error::InvalidOperation)?;
        let body = body.as_object().ok_or(Error::InvalidOperation)?;
        if !identifier(function) || body.keys().any(|key| !identifier(key)) {
            return Err(Error::InvalidOperation);
        }
        let tx = self.transaction(principal).await?;
        let candidates = tx.query_all_raw(Statement::from_sql_and_values(DbBackend::Postgres,
            "SELECT jsonb_build_object('names', coalesce(p.proargnames[1:p.pronargs], ARRAY[]::text[]), 'types', ARRAY(SELECT pg_catalog.format_type(t, NULL) FROM unnest(p.proargtypes::oid[]) t), 'required', p.pronargs - p.pronargdefaults, 'set', p.proretset, 'table', coalesce('t' = ANY(p.proargmodes), false)) AS value FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='founder_hub' AND p.proname=$1 AND p.prokind='f' AND has_function_privilege(p.oid,'EXECUTE')",
            [function.into()],
        )).await?;
        let candidates: Vec<Function> = candidates
            .into_iter()
            .filter_map(|row| {
                let value: Value = row.try_get("", "value").ok()?;
                serde_json::from_value(value).ok()
            })
            .filter(|candidate: &Function| {
                candidate.names.len() == candidate.types.len()
                    && body.keys().all(|name| candidate.names.contains(name))
                    && candidate
                        .names
                        .iter()
                        .take(candidate.required)
                        .all(|name| body.contains_key(name))
            })
            .collect();
        let [signature] = candidates.as_slice() else {
            return Err(Error::InvalidOperation);
        };
        let arguments: Vec<_> = signature
            .names
            .iter()
            .zip(&signature.types)
            .filter(|(name, _)| body.contains_key(*name))
            .collect();
        let columns = arguments
            .iter()
            .map(|(name, kind)| format!("\"{name}\" {kind}"))
            .collect::<Vec<_>>()
            .join(", ");
        let parameters = arguments.iter().map(|(name, _)| {
            format!("\"{name}\" => (SELECT \"{name}\" FROM jsonb_to_record($1::jsonb) AS input({columns}))")
        }).collect::<Vec<_>>().join(", ");
        let call = format!("founder_hub.\"{function}\"({parameters})");
        let source = if signature.table {
            format!("(SELECT * FROM {call})")
        } else {
            call
        };
        let sql = format!("SELECT to_jsonb(result) AS value FROM {source} AS result");
        let values = if arguments.is_empty() {
            vec![]
        } else {
            vec![Value::Object(body.clone()).into()]
        };
        let mut rows = tx
            .stream_raw(Statement::from_sql_and_values(
                DbBackend::Postgres,
                sql,
                values,
            ))
            .await?;
        let mut values = Vec::new();
        let mut size = 2_usize;
        while let Some(row) = rows.try_next().await? {
            let value: Value = row.try_get("", "value")?;
            size = size
                .saturating_add(value.to_string().len())
                .saturating_add(1);
            if size > max_bytes {
                return Err(Error::ResponseTooLarge);
            }
            values.push(value);
        }
        drop(rows);
        let value = if signature.set {
            Value::Array(values)
        } else {
            values.into_iter().next().unwrap_or(Value::Null)
        };
        let result = serde_json::from_value(value).map_err(|_| Error::InvalidResponse)?;
        tx.commit().await?;
        Ok(result)
    }
}

fn identifier(value: &str) -> bool {
    !value.is_empty()
        && value.len() <= 63
        && value
            .bytes()
            .all(|byte| byte.is_ascii_lowercase() || byte.is_ascii_digit() || byte == b'_')
        && !value.as_bytes()[0].is_ascii_digit()
}

#[cfg(test)]
mod tests {
    use super::{build_connect_options, normalize_connection_url, parse_max_connections};

    #[tokio::test]
    async fn pooler_connect_options_omit_extra_float_digits_on_the_wire() {
        use std::time::Duration;
        use tokio::io::AsyncReadExt;

        fn parse_startup_params(payload: &[u8]) -> std::collections::HashMap<String, String> {
            assert!(
                payload.len() >= 4 && payload[..4] == [0, 3, 0, 0],
                "expected PostgreSQL v3.0 StartupMessage, got {:?}",
                &payload[..payload.len().min(8)]
            );
            let mut params = std::collections::HashMap::new();
            let mut parts = payload[4..].split(|&b| b == 0);
            while let Some(key) = parts.next() {
                if key.is_empty() {
                    break;
                }
                let value = parts.next().expect("startup param value");
                params.insert(
                    String::from_utf8(key.to_vec()).unwrap(),
                    String::from_utf8(value.to_vec()).unwrap(),
                );
            }
            params
        }

        async fn capture_startup_params(
            pooler_mode: Option<&str>,
        ) -> std::collections::HashMap<String, String> {
            let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
            let addr = listener.local_addr().unwrap();
            let server = tokio::spawn(async move {
                let (mut socket, _) =
                    tokio::time::timeout(Duration::from_secs(5), listener.accept())
                        .await
                        .expect("timed out waiting for postgres client connection")
                        .unwrap();
                let mut header = [0_u8; 4];
                tokio::time::timeout(Duration::from_secs(5), socket.read_exact(&mut header))
                    .await
                    .expect("timed out reading startup length")
                    .unwrap();
                let len = u32::from_be_bytes(header) as usize;
                assert!(len >= 8, "startup packet too short: {len}");
                let mut payload = vec![0_u8; len - 4];
                tokio::time::timeout(Duration::from_secs(5), socket.read_exact(&mut payload))
                    .await
                    .expect("timed out reading startup payload")
                    .unwrap();
                payload
            });

            let url = format!(
                "postgres://u:p@127.0.0.1:{}/app?sslmode=disable",
                addr.port()
            );
            let options = build_connect_options(&url, 1, pooler_mode);
            let connect_res = sea_orm::Database::connect(options).await;
            let payload = tokio::time::timeout(Duration::from_secs(5), server)
                .await
                .unwrap_or_else(|_| {
                    panic!(
                        "server did not receive startup packet; connect returned: {connect_res:?}"
                    )
                })
                .unwrap();
            let params = parse_startup_params(&payload);
            assert_eq!(params.get("user").map(String::as_str), Some("u"));
            assert_eq!(params.get("database").map(String::as_str), Some("app"));
            assert_eq!(
                params.get("client_encoding").map(String::as_str),
                Some("UTF8")
            );
            params
        }

        let pooled = capture_startup_params(Some(" TRANSACTION ")).await;
        assert!(
            !pooled.contains_key("extra_float_digits"),
            "pooled startup packet must not send extra_float_digits: {pooled:?}"
        );

        let direct = capture_startup_params(None).await;
        assert!(
            direct.contains_key("extra_float_digits"),
            "direct startup packet should keep sqlx default extra_float_digits: {direct:?}"
        );

        let opted_out = capture_startup_params(Some("direct")).await;
        assert!(
            opted_out.contains_key("extra_float_digits"),
            "direct override should keep sqlx default extra_float_digits: {opted_out:?}"
        );
    }

    #[test]
    fn pooler_detection_handles_query_ports_and_direct_override() {
        assert!(
            build_connect_options("postgres://u:p@db.example.com:6432/app", 8, None)
                .get_url()
                .contains("statement-cache-capacity=0")
        );
        assert!(
            build_connect_options("postgres://u:p@db.example.com/app?port=6432", 8, None)
                .get_url()
                .contains("statement-cache-capacity=0")
        );
        assert!(
            !build_connect_options("postgres://u:p@db.example.com:6432/app", 8, Some("direct"))
                .get_url()
                .contains("statement-cache-capacity=0")
        );
    }

    #[test]
    fn max_connections_defaults_and_clamps() {
        assert_eq!(parse_max_connections(None), 10);
        assert_eq!(parse_max_connections(Some("")), 10);
        assert_eq!(parse_max_connections(Some("not-a-number")), 10);
        assert_eq!(parse_max_connections(Some("8")), 8);
        assert_eq!(parse_max_connections(Some("0")), 1);
        assert_eq!(parse_max_connections(Some("200")), 50);
    }

    #[test]
    fn transaction_pooler_urls_disable_statement_cache() {
        assert_eq!(
            normalize_connection_url(
                "postgres://u:p@db.example.com:5432/app?sslmode=require",
                None
            ),
            "postgres://u:p@db.example.com:5432/app?sslmode=require"
        );
        assert_eq!(
            normalize_connection_url(
                "postgres://u:p@db.example.com:6432/app?sslmode=require",
                None
            ),
            "postgres://u:p@db.example.com:6432/app?sslmode=require&statement-cache-capacity=0"
        );
        assert_eq!(
            normalize_connection_url("postgres://u:p@db.example.com:6543/app", None),
            "postgres://u:p@db.example.com:6543/app?statement-cache-capacity=0"
        );
        assert_eq!(
            normalize_connection_url(
                "postgres://u:p@db.example.com:5432/app",
                Some("transaction")
            ),
            "postgres://u:p@db.example.com:5432/app?statement-cache-capacity=0"
        );
        assert_eq!(
            normalize_connection_url(
                "postgres://u:p@db.example.com:6432/app?statement-cache-capacity=16",
                None
            ),
            "postgres://u:p@db.example.com:6432/app?statement-cache-capacity=16"
        );
    }
}
