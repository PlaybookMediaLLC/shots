use std::{
    collections::hash_map::RandomState,
    hash::{BuildHasher, Hash, Hasher},
    net::IpAddr,
    sync::{
        Arc,
        atomic::{AtomicUsize, Ordering},
    },
};

use anlg_api_auth::AuthContext;
use axum::{
    extract::Request,
    http::{HeaderMap, StatusCode},
    middleware::Next,
    response::{IntoResponse, Response},
};
use governor::{
    Quota, RateLimiter,
    clock::{Clock, DefaultClock},
    state::keyed::DefaultKeyedStateStore,
};

type KeyedLimiter = RateLimiter<String, DefaultKeyedStateStore<String>, DefaultClock>;
type IpKeyedLimiter = RateLimiter<u16, DefaultKeyedStateStore<u16>, DefaultClock>;

const IP_RATE_LIMIT_CLEANUP_EVERY: usize = 1024;
const IP_RATE_LIMIT_BUCKETS: u64 = 4096;
const UNKNOWN_CLIENT_IP_BUCKET: u16 = IP_RATE_LIMIT_BUCKETS as u16;
const MAX_RATE_LIMIT_QUEUE_WAIT: std::time::Duration = std::time::Duration::from_secs(1);

pub fn device_management_quota() -> Quota {
    // Five devices can poll the roster every five seconds and enrollment every fifteen seconds.
    Quota::with_period(std::time::Duration::from_millis(500))
        .unwrap()
        .allow_burst(std::num::NonZeroU32::new(20).unwrap())
}

#[derive(Clone)]
pub struct IpRateLimitState {
    limiter: Arc<IpKeyedLimiter>,
    bucket_hasher: Arc<RandomState>,
    checks: Arc<AtomicUsize>,
    cleanup_every: usize,
}

impl IpRateLimitState {
    pub fn new(quota: Quota) -> Self {
        Self::with_cleanup_every(quota, IP_RATE_LIMIT_CLEANUP_EVERY)
    }

    fn with_cleanup_every(quota: Quota, cleanup_every: usize) -> Self {
        assert!(cleanup_every > 0);
        Self {
            limiter: Arc::new(RateLimiter::keyed(quota)),
            bucket_hasher: Arc::new(RandomState::new()),
            checks: Arc::new(AtomicUsize::new(0)),
            cleanup_every,
        }
    }

    fn bucket(&self, client_ip: Option<IpAddr>) -> u16 {
        let Some(client_ip) = client_ip else {
            return UNKNOWN_CLIENT_IP_BUCKET;
        };
        let mut hasher = self.bucket_hasher.build_hasher();
        client_ip.hash(&mut hasher);
        (hasher.finish() % IP_RATE_LIMIT_BUCKETS) as u16
    }

    fn check(&self, client_ip: Option<IpAddr>) -> Result<(), std::time::Duration> {
        let bucket = self.bucket(client_ip);
        let result = self
            .limiter
            .check_key(&bucket)
            .map_err(|not_until| not_until.wait_time_from(DefaultClock::default().now()));

        let previous_checks = self.checks.fetch_add(1, Ordering::Relaxed);
        if previous_checks % self.cleanup_every == self.cleanup_every - 1 {
            self.limiter.retain_recent();
            self.limiter.shrink_to_fit();
        }

        result
    }
}

const USER_RATE_LIMIT_CLEANUP_EVERY: usize = 1024;
const REDIS_RATE_LIMIT_TIMEOUT: std::time::Duration = std::time::Duration::from_millis(75);
const REDIS_COOLDOWN_MS: u64 = 5_000;

/// Atomic GCRA rate limiter in Redis (Redis 6 & 7 compatible).
/// KEYS[1] = key, ARGV[1] = period_ms, ARGV[2] = burst.
/// Returns `{1, 0}` if allowed or `{0, wait_ms}` if rate limited.
const REDIS_GCRA_LUA: &str = r#"
if redis.replicate_commands then redis.replicate_commands() end
local key = KEYS[1]
local period = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local emission = period
local delay_tol = period * math.max(burst - 1, 0)
local tat = tonumber(redis.call('GET', key)) or now
local new_tat = math.max(tat, now) + emission
local allow_at = new_tat - delay_tol - emission
if now < allow_at then
  return {0, math.max(allow_at - now, 1)}
end
local ttl = math.max(new_tat - now, period) + 1000
redis.call('SET', key, tostring(new_tat), 'PX', ttl)
return {1, 0}
"#;

static REDIS_GCRA_SCRIPT: std::sync::LazyLock<redis::Script> =
    std::sync::LazyLock::new(|| redis::Script::new(REDIS_GCRA_LUA));

static REDIS_COOLDOWN_UNTIL_MS: std::sync::atomic::AtomicU64 = std::sync::atomic::AtomicU64::new(0);

fn now_epoch_ms() -> u64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

pub async fn connect_redis(url: Option<&str>) -> Option<redis::aio::ConnectionManager> {
    let url = url?.trim();
    if url.is_empty() {
        return None;
    }
    let client = match redis::Client::open(url) {
        Ok(client) => client,
        Err(error) => {
            tracing::warn!(%error, "invalid REDIS_URL; falling back to in-memory rate limits");
            return None;
        }
    };
    let config = redis::aio::ConnectionManagerConfig::new()
        .set_connection_timeout(std::time::Duration::from_secs(2))
        .set_response_timeout(REDIS_RATE_LIMIT_TIMEOUT)
        .set_number_of_retries(0);
    match tokio::time::timeout(
        std::time::Duration::from_secs(3),
        redis::aio::ConnectionManager::new_with_config(client, config),
    )
    .await
    {
        Ok(Ok(manager)) => {
            tracing::info!("connected Redis distributed rate limiter");
            Some(manager)
        }
        Ok(Err(error)) => {
            tracing::warn!(%error, "failed to connect Redis; falling back to in-memory rate limits");
            None
        }
        Err(_) => {
            tracing::warn!("timed out connecting to Redis; falling back to in-memory rate limits");
            None
        }
    }
}

#[derive(Clone)]
struct RedisQuotaConfig {
    conn: redis::aio::ConnectionManager,
    namespace: Arc<str>,
    pro_period_ms: u64,
    pro_burst: u32,
    free_period_ms: u64,
    free_burst: u32,
}

#[derive(Clone)]
pub struct RateLimitState {
    limiter_pro: Arc<KeyedLimiter>,
    limiter_free: Arc<KeyedLimiter>,
    redis: Option<RedisQuotaConfig>,
    checks: Arc<AtomicUsize>,
    cleanup_every: usize,
    enforce_in_debug: bool,
}

impl RateLimitState {
    pub fn builder() -> RateLimitStateBuilder {
        RateLimitStateBuilder {
            pro: None,
            free: None,
            namespace: "default",
            redis: None,
            cleanup_every: USER_RATE_LIMIT_CLEANUP_EVERY,
            enforce_in_debug: false,
        }
    }

    fn maybe_cleanup(&self) {
        let previous_checks = self.checks.fetch_add(1, Ordering::Relaxed);
        if previous_checks % self.cleanup_every == self.cleanup_every - 1 {
            self.limiter_pro.retain_recent();
            self.limiter_free.retain_recent();
            let cleanup_cycle = previous_checks / self.cleanup_every;
            if cleanup_cycle % 16 == 15 {
                self.limiter_pro.shrink_to_fit();
                self.limiter_free.shrink_to_fit();
            }
        }
    }

    fn check(&self, auth: &AuthContext) -> Result<(), std::time::Duration> {
        let limiter = if auth.claims.is_paid() {
            &self.limiter_pro
        } else {
            &self.limiter_free
        };
        let result = limiter
            .check_key(&auth.claims.sub)
            .map_err(|not_until| not_until.wait_time_from(DefaultClock::default().now()));
        self.maybe_cleanup();
        result
    }

    async fn check_distributed(&self, auth: &AuthContext) -> Result<(), std::time::Duration> {
        if let Some(cfg) = &self.redis
            && now_epoch_ms() >= REDIS_COOLDOWN_UNTIL_MS.load(Ordering::Relaxed)
        {
            let (tier, period_ms, burst) = if auth.claims.is_paid() {
                ("pro", cfg.pro_period_ms, cfg.pro_burst)
            } else {
                ("free", cfg.free_period_ms, cfg.free_burst)
            };
            let key = format!("fh:rl:{}:{}:{}", cfg.namespace, tier, auth.claims.sub);
            let mut conn = cfg.conn.clone();
            let eval = tokio::time::timeout(
                REDIS_RATE_LIMIT_TIMEOUT,
                REDIS_GCRA_SCRIPT
                    .key(&key)
                    .arg(period_ms)
                    .arg(burst)
                    .invoke_async::<(i64, i64)>(&mut conn),
            )
            .await;
            match eval {
                Ok(Ok((1, _))) => return Ok(()),
                Ok(Ok((_, wait_ms))) => {
                    return Err(std::time::Duration::from_millis(wait_ms.max(1) as u64));
                }
                Ok(Err(error)) => {
                    REDIS_COOLDOWN_UNTIL_MS.store(
                        now_epoch_ms().saturating_add(REDIS_COOLDOWN_MS),
                        Ordering::Relaxed,
                    );
                    tracing::warn!(%error, namespace = %cfg.namespace, "Redis rate-limit error; falling back to local governor");
                }
                Err(_) => {
                    REDIS_COOLDOWN_UNTIL_MS.store(
                        now_epoch_ms().saturating_add(REDIS_COOLDOWN_MS),
                        Ordering::Relaxed,
                    );
                    tracing::warn!(namespace = %cfg.namespace, "Redis rate-limit timeout; falling back to local governor");
                }
            }
        }
        self.check(auth)
    }

    async fn wait(&self, auth: &AuthContext) {
        let limiter = if auth.claims.is_paid() {
            &self.limiter_pro
        } else {
            &self.limiter_free
        };
        limiter.until_key_ready(&auth.claims.sub).await;
        self.maybe_cleanup();
    }
}

pub struct RateLimitStateBuilder {
    pro: Option<Quota>,
    free: Option<Quota>,
    namespace: &'static str,
    redis: Option<redis::aio::ConnectionManager>,
    cleanup_every: usize,
    enforce_in_debug: bool,
}

impl RateLimitStateBuilder {
    pub fn pro(mut self, quota: Quota) -> Self {
        self.pro = Some(quota);
        self
    }

    pub fn free(mut self, quota: Quota) -> Self {
        self.free = Some(quota);
        self
    }

    pub fn namespace(mut self, namespace: &'static str) -> Self {
        self.namespace = namespace;
        self
    }

    pub fn redis(mut self, redis: Option<redis::aio::ConnectionManager>) -> Self {
        self.redis = redis;
        self
    }

    #[cfg(test)]
    pub fn with_cleanup_every(mut self, cleanup_every: usize) -> Self {
        assert!(cleanup_every > 0);
        self.cleanup_every = cleanup_every;
        self
    }

    #[cfg(test)]
    pub fn enforce_in_debug(mut self) -> Self {
        self.enforce_in_debug = true;
        self
    }

    pub fn build(self) -> RateLimitState {
        let pro = self.pro.expect("pro quota is required");
        let free = self.free.expect("free quota is required");
        let redis = self.redis.map(|conn| RedisQuotaConfig {
            conn,
            namespace: Arc::from(self.namespace),
            pro_period_ms: pro.replenish_interval().as_millis().max(1) as u64,
            pro_burst: pro.burst_size().get(),
            free_period_ms: free.replenish_interval().as_millis().max(1) as u64,
            free_burst: free.burst_size().get(),
        });
        RateLimitState {
            limiter_pro: Arc::new(RateLimiter::keyed(pro)),
            limiter_free: Arc::new(RateLimiter::keyed(free)),
            redis,
            checks: Arc::new(AtomicUsize::new(0)),
            cleanup_every: self.cleanup_every,
            enforce_in_debug: self.enforce_in_debug,
        }
    }
}

pub async fn rate_limit(
    axum::extract::State(state): axum::extract::State<RateLimitState>,
    request: Request,
    next: Next,
) -> Result<Response, Response> {
    if cfg!(debug_assertions) && !state.enforce_in_debug {
        return Ok(next.run(request).await);
    }

    if let Some(auth) = request.extensions().get::<AuthContext>() {
        if let Err(wait) = state.check_distributed(auth).await {
            let retry_after = wait.as_secs().max(1).to_string();
            return Err((
                StatusCode::TOO_MANY_REQUESTS,
                [
                    ("retry-after", retry_after.as_str()),
                    ("cache-control", "no-store"),
                ],
                "rate limit exceeded",
            )
                .into_response());
        }
    }

    Ok(next.run(request).await)
}

pub async fn wait_for_rate_limit(
    axum::extract::State(state): axum::extract::State<RateLimitState>,
    request: Request,
    next: Next,
) -> Response {
    if !cfg!(debug_assertions)
        && let Some(auth) = request.extensions().get::<AuthContext>()
        && tokio::time::timeout(MAX_RATE_LIMIT_QUEUE_WAIT, state.wait(auth))
            .await
            .is_err()
    {
        return (
            StatusCode::TOO_MANY_REQUESTS,
            [("retry-after", "1"), ("cache-control", "no-store")],
            "rate limit exceeded",
        )
            .into_response();
    }

    next.run(request).await
}

pub async fn rate_limit_by_ip(
    axum::extract::State(state): axum::extract::State<IpRateLimitState>,
    request: Request,
    next: Next,
) -> Result<Response, Response> {
    if cfg!(debug_assertions) {
        return Ok(next.run(request).await);
    }

    if let Err(wait) = state.check(trusted_client_ip(request.headers())) {
        let retry_after = wait.as_secs().max(1).to_string();
        return Err((
            StatusCode::TOO_MANY_REQUESTS,
            [
                ("retry-after", retry_after.as_str()),
                ("cache-control", "no-store"),
            ],
            "rate limit exceeded",
        )
            .into_response());
    }

    Ok(next.run(request).await)
}

fn trusted_client_ip(headers: &HeaderMap) -> Option<IpAddr> {
    crate::proxy::client_ip::resolve_client_ip(headers)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn device_quota_sustains_five_devices_polling_without_removing_the_limit() {
        let clock = governor::clock::FakeRelativeClock::default();
        let limiter = RateLimiter::direct_with_clock(device_management_quota(), clock.clone());
        for seconds in (0..120).step_by(5) {
            let requests = if seconds % 15 == 0 { 10 } else { 5 };
            for _ in 0..requests {
                assert!(
                    limiter.check().is_ok(),
                    "normal polling throttled at {seconds}s"
                );
            }
            clock.advance(std::time::Duration::from_secs(5));
        }
        assert!((0..21).any(|_| limiter.check().is_err()));
    }

    #[test]
    fn limits_repeated_requests_per_user() {
        let quota = Quota::with_period(std::time::Duration::from_secs(60))
            .unwrap()
            .allow_burst(std::num::NonZeroU32::new(1).unwrap());
        let state = RateLimitState::builder().pro(quota).free(quota).build();
        let auth = AuthContext {
            shots: None,
            token: "token".to_string(),
            claims: anlg_api_auth::Claims {
                sub: "user-a".to_string(),
                email: None,
                entitlements: Vec::new(),
                subscription_status: None,
                trial_end: None,
                has_payment_method: None,
                referral_extension: None,
            },
        };

        assert!(state.check(&auth).is_ok());
        assert!(state.check(&auth).is_err());
    }

    #[test]
    fn limits_repeated_requests_per_normalized_client_ip_header() {
        let quota = Quota::with_period(std::time::Duration::from_secs(60))
            .unwrap()
            .allow_burst(std::num::NonZeroU32::new(1).unwrap());
        let state = IpRateLimitState::new(quota);
        let headers = HeaderMap::from_iter([(
            "x-forwarded-for".parse().unwrap(),
            "2001:0db8::1".parse().unwrap(),
        )]);
        let client_ip = trusted_client_ip(&headers);

        assert_eq!(client_ip, Some("2001:db8::1".parse().unwrap()));
        assert!(state.check(client_ip).is_ok());
        assert!(state.check(client_ip).is_err());
    }

    #[test]
    fn trusted_client_ip_ignores_spoofable_do_header_and_uses_rightmost_forwarded_hop() {
        let headers = HeaderMap::from_iter([
            (
                "do-connecting-ip".parse().unwrap(),
                "198.51.100.10".parse().unwrap(),
            ),
            ("x-real-ip".parse().unwrap(), "203.0.113.2".parse().unwrap()),
        ]);

        assert_eq!(trusted_client_ip(&headers), None);
        assert_eq!(trusted_client_ip(&HeaderMap::new()), None);

        let headers = HeaderMap::from_iter([
            (
                "do-connecting-ip".parse().unwrap(),
                "198.51.100.10".parse().unwrap(),
            ),
            (
                "x-forwarded-for".parse().unwrap(),
                "192.0.2.55, 203.0.113.1".parse().unwrap(),
            ),
        ]);

        assert_eq!(
            trusted_client_ip(&headers),
            Some("203.0.113.1".parse().unwrap())
        );
    }

    #[test]
    fn periodically_discards_stale_ip_keys() {
        let quota = Quota::with_period(std::time::Duration::from_millis(1))
            .unwrap()
            .allow_burst(std::num::NonZeroU32::new(1).unwrap());
        let state = IpRateLimitState::with_cleanup_every(quota, 2);

        let first_ip = "198.51.100.1".parse().unwrap();
        let first_bucket = state.bucket(Some(first_ip));
        let second_ip = (2..=254)
            .map(|last_octet| format!("198.51.100.{last_octet}").parse().unwrap())
            .find(|address| state.bucket(Some(*address)) != first_bucket)
            .unwrap();

        assert!(state.check(Some(first_ip)).is_ok());
        std::thread::sleep(std::time::Duration::from_millis(10));
        assert!(state.check(Some(second_ip)).is_ok());

        assert_eq!(state.limiter.len(), 1);
    }

    #[test]
    fn distinct_fly_addresses_cannot_create_more_than_the_fixed_bucket_count() {
        let quota = Quota::with_period(std::time::Duration::from_secs(60))
            .unwrap()
            .allow_burst(std::num::NonZeroU32::new(1).unwrap());
        let state = IpRateLimitState::with_cleanup_every(quota, usize::MAX);

        for suffix in 0..10_000_u128 {
            let _ = state.check(Some(IpAddr::V6(std::net::Ipv6Addr::from(suffix))));
        }

        assert!(state.limiter.len() <= IP_RATE_LIMIT_BUCKETS as usize);
    }

    #[test]
    fn periodically_discards_stale_user_keys() {
        let quota = Quota::with_period(std::time::Duration::from_millis(20))
            .unwrap()
            .allow_burst(std::num::NonZeroU32::new(1).unwrap());
        let state = RateLimitState::builder()
            .pro(quota)
            .free(quota)
            .with_cleanup_every(2)
            .build();
        let make_auth = |sub: &str, paid: bool| AuthContext {
            shots: None,
            token: "token".to_string(),
            claims: anlg_api_auth::Claims {
                sub: sub.to_string(),
                email: None,
                entitlements: if paid {
                    vec!["hyprnote_pro".to_string()]
                } else {
                    Vec::new()
                },
                subscription_status: None,
                trial_end: None,
                has_payment_method: None,
                referral_extension: None,
            },
        };

        assert!(state.check(&make_auth("free-1", false)).is_ok());
        assert!(state.check(&make_auth("pro-1", true)).is_ok());
        std::thread::sleep(std::time::Duration::from_millis(60));
        assert!(state.check(&make_auth("free-2", false)).is_ok());
        assert!(state.check(&make_auth("free-3", false)).is_ok());

        assert!(state.limiter_free.len() <= 2);
        assert_eq!(state.limiter_pro.len(), 0);
    }

    #[tokio::test]
    async fn connect_redis_returns_none_for_missing_or_invalid_url() {
        assert!(connect_redis(None).await.is_none());
        assert!(connect_redis(Some("   ")).await.is_none());
        assert!(connect_redis(Some("not-a-valid-redis-url")).await.is_none());
    }
}
