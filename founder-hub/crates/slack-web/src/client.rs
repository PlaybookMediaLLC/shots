use anlg_http::HttpClient;

use crate::error::Error;
use crate::types::{
    ListConversationsResponse, PostMessageRequest, PostMessageResponse, SlackResponse,
};

// Nango's Slack provider base URL already includes `/api`.
const POST_MESSAGE_PATH: &str = "/chat.postMessage";
const LIST_CONVERSATIONS_PATH: &str =
    "/conversations.list?exclude_archived=true&limit=200&types=public_channel,private_channel";

pub struct SlackWebClient<C> {
    http: C,
}

impl<C: HttpClient> SlackWebClient<C> {
    pub fn new(http: C) -> Self {
        Self { http }
    }

    pub async fn post_message(
        &self,
        req: PostMessageRequest,
    ) -> Result<PostMessageResponse, Error> {
        let body = serde_json::to_vec(&req)?;
        let bytes = self
            .http
            .post(POST_MESSAGE_PATH, body, "application/json")
            .await
            .map_err(Error::Http)?;
        let response: SlackResponse<PostMessageResponse> = serde_json::from_slice(&bytes)?;
        response.into_result()
    }

    pub async fn list_conversations(&self) -> Result<ListConversationsResponse, Error> {
        const MAX_PAGES: usize = 20;
        let mut all_channels = Vec::new();
        let mut cursor: Option<String> = None;

        for _ in 0..MAX_PAGES {
            let path = match cursor.as_deref() {
                Some(c) => format!(
                    "{LIST_CONVERSATIONS_PATH}&cursor={}",
                    percent_encode_query_value(c)
                ),
                None => LIST_CONVERSATIONS_PATH.to_string(),
            };
            let bytes = self.http.get(&path).await.map_err(Error::Http)?;
            let response: SlackResponse<ListConversationsResponse> =
                serde_json::from_slice(&bytes)?;
            let page = response.into_result()?;
            all_channels.extend(page.channels);
            let next = page
                .response_metadata
                .and_then(|meta| meta.next_cursor)
                .filter(|c| !c.is_empty());
            if next.is_none() || next == cursor {
                break;
            }
            cursor = next;
        }

        Ok(ListConversationsResponse {
            channels: all_channels,
            response_metadata: None,
        })
    }
}

fn percent_encode_query_value(input: &str) -> String {
    let mut encoded = String::with_capacity(input.len());
    for byte in input.bytes() {
        if byte.is_ascii_alphanumeric() || matches!(byte, b'-' | b'_' | b'.' | b'~') {
            encoded.push(byte as char);
        } else {
            use std::fmt::Write;
            let _ = write!(encoded, "%{byte:02X}");
        }
    }
    encoded
}
