use anlg_meeting_import::parse_vtt;
use anlg_nango::OwnedNangoProxy;
use url::Url;

pub mod fathom;
pub mod google_meet;
pub mod teams;
pub mod webex;

pub use anlg_meeting_import::ImportFile;

pub struct ImportResult {
    pub files: Vec<ImportFile>,
    pub warnings: Vec<String>,
}

const MAX_PAGES: usize = 20;
const LOOKBACK_WINDOWS: i64 = 6;
const WINDOW_DAYS: i64 = 29;

fn recording_windows() -> Vec<(chrono::NaiveDate, chrono::NaiveDate)> {
    let mut end = chrono::Utc::now().date_naive();
    let mut windows = Vec::with_capacity(LOOKBACK_WINDOWS as usize);
    for _ in 0..LOOKBACK_WINDOWS {
        let start = end - chrono::Duration::days(WINDOW_DAYS);
        windows.push((start, end));
        end = start - chrono::Duration::days(1);
    }
    windows
}

const VTT_DOWNLOAD_TIMEOUT: std::time::Duration = std::time::Duration::from_secs(30);
const MAX_VTT_BYTES: usize = 25 * 1024 * 1024;

fn validate_vtt_download_url(download_url: &str) -> Option<(String, String)> {
    let url = Url::parse(download_url).ok()?;
    if url.scheme() != "https" || !url.username().is_empty() || url.password().is_some() {
        return None;
    }
    let host = url.host_str()?.trim_end_matches('.').to_ascii_lowercase();
    if host.parse::<std::net::IpAddr>().is_ok() {
        return None;
    }
    let allowed = [
        "webex.com",
        "webexapis.com",
        "microsoft.com",
        "sharepoint.com",
        "sharepoint.us",
        "googleapis.com",
        "fathom.video",
    ]
    .iter()
    .any(|domain| host == *domain || host.ends_with(&format!(".{domain}")));
    if !allowed {
        return None;
    }
    let origin = url.origin().ascii_serialization();
    let path = match url.query() {
        Some(query) => format!("{}?{query}", url.path()),
        None => url.path().to_string(),
    };
    Some((origin, path))
}

async fn download_vtt(
    proxy: &OwnedNangoProxy,
    download_url: &str,
) -> Vec<anlg_meeting_import::TranscriptSegment> {
    let Some((origin, path)) = validate_vtt_download_url(download_url) else {
        return Vec::new();
    };
    let response = match proxy.clone().base_url_override(origin).get(&path) {
        Ok(request) => match request.timeout(VTT_DOWNLOAD_TIMEOUT).send().await {
            Ok(response) => response,
            Err(_) => return Vec::new(),
        },
        Err(_) => return Vec::new(),
    };
    read_bounded_vtt(response).await
}

pub(super) async fn read_bounded_vtt(
    mut response: reqwest::Response,
) -> Vec<anlg_meeting_import::TranscriptSegment> {
    if !response.status().is_success() {
        return Vec::new();
    }
    if response
        .content_length()
        .is_some_and(|len| len > MAX_VTT_BYTES as u64)
    {
        return Vec::new();
    }
    let mut bytes = Vec::new();
    loop {
        match response.chunk().await {
            Ok(Some(chunk)) => {
                if bytes.len().saturating_add(chunk.len()) > MAX_VTT_BYTES {
                    return Vec::new();
                }
                bytes.extend_from_slice(&chunk);
            }
            Ok(None) => break,
            Err(_) => return Vec::new(),
        }
    }
    let Ok(body) = std::str::from_utf8(&bytes) else {
        return Vec::new();
    };
    parse_vtt(body)
}

#[cfg(test)]
mod tests {
    use super::validate_vtt_download_url;

    #[test]
    fn validate_vtt_download_url_enforces_https_and_provider_allowlist() {
        assert!(
            validate_vtt_download_url("https://webexapis.com/v1/transcripts/abc?format=vtt")
                .is_some()
        );
        assert!(
            validate_vtt_download_url("https://acme.sharepoint.com/sites/eng/transcript.vtt")
                .is_some()
        );
        assert!(validate_vtt_download_url("http://webexapis.com/v1/transcripts/abc").is_none());
        assert!(validate_vtt_download_url("https://169.254.169.254/latest/meta-data").is_none());
        assert!(validate_vtt_download_url("https://attacker.example/vtt").is_none());
        assert!(validate_vtt_download_url("https://user:pass@webexapis.com/v1/t").is_none());
        assert!(validate_vtt_download_url("https://evil-webex.com/v1/t").is_none());
    }
}
