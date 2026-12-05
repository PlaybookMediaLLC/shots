use anlg_nango::OwnedNangoProxy;
use anlg_zoom::{
    RecordingMeeting, TranscriptSegment, ZoomClient, meeting_has_content, meeting_json, parse_vtt,
};
use chrono::{Duration, Utc};
use serde_json::Value;
use std::collections::HashSet;
use url::Url;

const RECORDING_WINDOWS: i64 = 6;
const RECORDING_WINDOW_DAYS: i64 = 29;
const MAX_PAGES_PER_WINDOW: usize = 20;

pub struct ZoomImportFile {
    pub path: String,
    pub name: String,
    pub content: String,
}

pub struct ZoomImportResult {
    pub files: Vec<ZoomImportFile>,
    pub warnings: Vec<String>,
}

pub async fn import_meetings(
    client: &ZoomClient<anlg_nango::OwnedNangoHttpClient>,
    proxy: &OwnedNangoProxy,
    known_meeting_ids: &[String],
) -> Result<ZoomImportResult, String> {
    let mut known = known_meeting_ids.iter().cloned().collect::<HashSet<_>>();
    let mut recordings = Vec::new();
    let mut warnings = Vec::new();

    for (from, to) in recording_windows() {
        let mut next_page_token = None;
        for _ in 0..MAX_PAGES_PER_WINDOW {
            let page = client
                .list_user_recordings(from, to, next_page_token.as_deref())
                .await
                .map_err(|error| format!("could not list Zoom recordings: {error}"))?;
            recordings.extend(page.meetings);
            let next = page.next_page_token.filter(|token| !token.is_empty());
            if next.as_ref() == next_page_token.as_ref() {
                break;
            }
            match next {
                Some(token) => next_page_token = Some(token),
                None => break,
            }
        }
    }

    let mut files = Vec::new();
    let mut without_content = 0;
    for recording in recordings {
        let Some(external_id) = recording.external_id() else {
            continue;
        };
        if !known.insert(external_id) {
            continue;
        }

        let summary = match recording.meeting_id() {
            Some(meeting_id) => client
                .get_meeting_summary(&meeting_id)
                .await
                .map_err(|error| format!("could not read a Zoom meeting summary: {error}"))?,
            None => None,
        };
        let transcript = match recording
            .transcript_file()
            .and_then(|file| file.download_url.as_deref().filter(|url| !url.is_empty()))
        {
            Some(download_url) => download_transcript(proxy, download_url).await,
            None => Vec::new(),
        };

        if !meeting_has_content(summary.as_ref(), &transcript) {
            without_content += 1;
            continue;
        }

        let Some(meeting) = meeting_json(&recording, summary.as_ref(), transcript) else {
            continue;
        };
        files.push(meeting_file(&recording, meeting)?);
    }

    if files.is_empty() && without_content == 0 {
        warnings.push(
            "Zoom did not return any accessible cloud recordings for this account.".to_string(),
        );
    }
    if without_content > 0 {
        warnings.push(format!(
            "{without_content} Zoom recordings did not include notes or transcripts for this account or plan."
        ));
    }

    Ok(ZoomImportResult { files, warnings })
}

fn meeting_file(recording: &RecordingMeeting, meeting: Value) -> Result<ZoomImportFile, String> {
    let id = recording
        .external_id()
        .ok_or_else(|| "Zoom recording is missing an id".to_string())?;
    let safe_id = safe_file_component(&id);
    Ok(ZoomImportFile {
        path: format!("oauth://zoom/{safe_id}.json"),
        name: format!("{safe_id}.json"),
        content: serde_json::to_string(&meeting)
            .map_err(|error| format!("could not save a Zoom meeting: {error}"))?,
    })
}

fn recording_windows() -> Vec<(chrono::NaiveDate, chrono::NaiveDate)> {
    let mut end = Utc::now().date_naive();
    let mut windows = Vec::with_capacity(RECORDING_WINDOWS as usize);
    for _ in 0..RECORDING_WINDOWS {
        let start = end - Duration::days(RECORDING_WINDOW_DAYS);
        windows.push((start, end));
        end = start - Duration::days(1);
    }
    windows
}

const TRANSCRIPT_DOWNLOAD_TIMEOUT: std::time::Duration = std::time::Duration::from_secs(30);
const MAX_TRANSCRIPT_BYTES: usize = 25 * 1024 * 1024;

fn validate_zoom_download_url(download_url: &str) -> Option<(String, String)> {
    let url = Url::parse(download_url).ok()?;
    if url.scheme() != "https" || !url.username().is_empty() || url.password().is_some() {
        return None;
    }
    let host = url.host_str()?.trim_end_matches('.').to_ascii_lowercase();
    if host.parse::<std::net::IpAddr>().is_ok() {
        return None;
    }
    let allowed = ["zoom.us", "zoomgov.com", "zoom.com"]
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

async fn download_transcript(
    proxy: &OwnedNangoProxy,
    download_url: &str,
) -> Vec<TranscriptSegment> {
    let Some((origin, path)) = validate_zoom_download_url(download_url) else {
        return Vec::new();
    };
    let mut response = match proxy.clone().base_url_override(origin).get(&path) {
        Ok(request) => match request.timeout(TRANSCRIPT_DOWNLOAD_TIMEOUT).send().await {
            Ok(response) => response,
            Err(_) => return Vec::new(),
        },
        Err(_) => return Vec::new(),
    };
    if !response.status().is_success() {
        return Vec::new();
    }
    if response
        .content_length()
        .is_some_and(|len| len > MAX_TRANSCRIPT_BYTES as u64)
    {
        return Vec::new();
    }
    let mut bytes = Vec::new();
    loop {
        match response.chunk().await {
            Ok(Some(chunk)) => {
                if bytes.len().saturating_add(chunk.len()) > MAX_TRANSCRIPT_BYTES {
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

fn safe_file_component(value: &str) -> String {
    let sanitized = value
        .chars()
        .map(|character| {
            if character.is_ascii_alphanumeric() || matches!(character, '-' | '_') {
                character
            } else {
                '-'
            }
        })
        .collect::<String>();
    if sanitized.is_empty() {
        "meeting".to_string()
    } else {
        sanitized
    }
}

#[cfg(test)]
mod tests {
    use super::validate_zoom_download_url;

    #[test]
    fn validate_zoom_download_url_enforces_https_and_zoom_domains() {
        assert!(validate_zoom_download_url("https://us06web.zoom.us/rec/download/abc").is_some());
        assert!(validate_zoom_download_url("https://zoomgov.com/rec/download/abc").is_some());
        assert!(validate_zoom_download_url("http://us06web.zoom.us/rec/download/abc").is_none());
        assert!(validate_zoom_download_url("https://127.0.0.1/rec/download/abc").is_none());
        assert!(validate_zoom_download_url("https://evil-zoom.us/rec/download/abc").is_none());
        assert!(validate_zoom_download_url("https://user@zoom.us/rec/download/abc").is_none());
    }
}
