use anlg_meeting_capture::{CaptureProviderKind, MeetingReference};
use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct CapturePolicy {
    pub workspace_id: String,
    pub capture_enabled: bool,
    pub allowed_providers: Vec<CaptureProviderKind>,
    pub bot_name: String,
    #[serde(default)]
    pub disclosure_text: Option<String>,
    pub skip_if_desktop_capture: bool,
}

impl CapturePolicy {
    pub fn default_off(workspace_id: impl Into<String>) -> Self {
        Self {
            workspace_id: workspace_id.into(),
            capture_enabled: false,
            allowed_providers: vec![CaptureProviderKind::Anarlog],
            bot_name: "Shots Founder Hub Notetaker".into(),
            disclosure_text: None,
            skip_if_desktop_capture: true,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct CalendarEventInput {
    pub calendar_event_id: String,
    pub title: String,
    pub starts_at: DateTime<Utc>,
    #[serde(default)]
    pub ends_at: Option<DateTime<Utc>>,
    pub meeting: MeetingReference,
    pub provider: CaptureProviderKind,
    pub owner_user_id: String,
    #[serde(default)]
    pub opt_out: bool,
    #[serde(default)]
    pub desktop_capture_active: bool,
    #[serde(default)]
    pub canceled: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum ScheduledCaptureStatus {
    Pending,
    Skipped,
    Canceled,
    Dispatched,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ScheduledCapture {
    pub workspace_id: String,
    pub calendar_event_id: String,
    pub job_id: Option<String>,
    pub title: String,
    pub starts_at: DateTime<Utc>,
    pub ends_at: Option<DateTime<Utc>>,
    pub meeting: MeetingReference,
    pub provider: CaptureProviderKind,
    pub owner_user_id: String,
    pub status: ScheduledCaptureStatus,
    pub skip_reason: Option<String>,
    pub bot_name: String,
    pub disclosure_text: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ScheduleDecision {
    Pending,
    Skipped(&'static str),
    Canceled(&'static str),
}

pub fn decide_schedule(policy: &CapturePolicy, event: &CalendarEventInput) -> ScheduleDecision {
    if event.canceled {
        return ScheduleDecision::Canceled("calendar_event_canceled");
    }
    if event.opt_out {
        return ScheduleDecision::Canceled("event_opt_out");
    }
    if !policy.capture_enabled {
        return ScheduleDecision::Skipped("capture_policy_disabled");
    }
    if !policy.allowed_providers.contains(&event.provider) {
        return ScheduleDecision::Skipped("provider_not_allowed");
    }
    if event.desktop_capture_active && policy.skip_if_desktop_capture {
        return ScheduleDecision::Skipped("desktop_capture_duplicate");
    }
    ScheduleDecision::Pending
}

pub fn scheduled_job_id(calendar_event_id: &str) -> String {
    use sha2::{Digest, Sha256};

    let is_plain_safe = !calendar_event_id.is_empty()
        && calendar_event_id.len() <= 100
        && calendar_event_id
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || b"-_.".contains(&byte));
    if is_plain_safe {
        return format!("cal-{calendar_event_id}");
    }

    let digest = Sha256::digest(calendar_event_id.as_bytes());
    let mut hash_hex = String::with_capacity(16);
    for byte in &digest[..8] {
        use std::fmt::Write;
        let _ = write!(&mut hash_hex, "{byte:02x}");
    }

    // Reserve space for "cal-" (4) + "-" (1) + 16 hex chars (16) = 21 bytes so
    // `job_id.len() <= 124` and `format!("bot-{job_id}").len() <= 128`.
    let mut prefix = String::with_capacity(99);
    for byte in calendar_event_id.bytes().take(99) {
        if byte.is_ascii_alphanumeric() || b"-_.".contains(&byte) {
            prefix.push(byte as char);
        } else {
            prefix.push('-');
        }
    }
    if prefix.is_empty() {
        format!("cal-event-{hash_hex}")
    } else {
        format!("cal-{prefix}-{hash_hex}")
    }
}

#[cfg(test)]
mod tests {
    use anlg_meeting_capture::{MeetingPlatform, MeetingReference};
    use chrono::DateTime;

    use super::*;

    fn event() -> CalendarEventInput {
        CalendarEventInput {
            calendar_event_id: "evt-1".into(),
            title: "Standup".into(),
            starts_at: DateTime::parse_from_rfc3339("2026-08-21T15:00:00Z")
                .unwrap()
                .with_timezone(&Utc),
            ends_at: None,
            meeting: MeetingReference {
                platform: MeetingPlatform::GoogleMeet,
                url: "https://meet.google.com/aaa-bbbb-ccc".into(),
                external_id: None,
                calendar_event_id: Some("evt-1".into()),
            },
            provider: CaptureProviderKind::Anarlog,
            owner_user_id: "owner-a".into(),
            opt_out: false,
            desktop_capture_active: false,
            canceled: false,
        }
    }

    #[test]
    fn schedules_only_enabled_non_duplicate_events() {
        let disabled = CapturePolicy::default_off("workspace-a");
        let mut enabled = disabled.clone();
        enabled.capture_enabled = true;
        let mut opted_out = event();
        opted_out.opt_out = true;
        let mut desktop = event();
        desktop.desktop_capture_active = true;

        for (policy, event, expected) in [
            (
                &disabled,
                event(),
                ScheduleDecision::Skipped("capture_policy_disabled"),
            ),
            (&enabled, event(), ScheduleDecision::Pending),
            (
                &enabled,
                opted_out,
                ScheduleDecision::Canceled("event_opt_out"),
            ),
            (
                &enabled,
                desktop,
                ScheduleDecision::Skipped("desktop_capture_duplicate"),
            ),
        ] {
            assert_eq!(decide_schedule(policy, &event), expected);
        }
    }

    #[test]
    fn job_ids_are_stable_identifiers_for_the_same_calendar_event() {
        assert_eq!(scheduled_job_id("evt-1"), "cal-evt-1");
        assert_eq!(scheduled_job_id("evt-1"), scheduled_job_id("evt-1"));

        let graph_a = format!("AAMk{}", "a".repeat(148));
        let graph_b = format!("AAMk{}b", "a".repeat(147));
        let id_a = scheduled_job_id(&graph_a);
        let id_b = scheduled_job_id(&graph_b);
        assert!(format!("bot-{id_a}").len() <= 128);
        assert!(format!("bot-{id_b}").len() <= 128);
        assert_ne!(id_a, id_b);
        assert_ne!(scheduled_job_id("evt:1"), scheduled_job_id("evt/1"));
    }
}
