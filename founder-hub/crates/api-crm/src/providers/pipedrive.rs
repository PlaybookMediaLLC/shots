use anlg_api_nango::NangoIntegrationId;
use anlg_nango::OwnedNangoHttpClient;
use futures_util::future::BoxFuture;
use serde_json::Value;

use crate::contacts::{CrmContact, CrmContactQuery};
use crate::error::{CrmError, Result};

use super::CrmProvider;

pub const PROVIDER: CrmProvider = CrmProvider {
    id: "pipedrive",
    name: "Pipedrive",
    nango_integration_id: anlg_api_nango::Pipedrive::ID,
    search,
};

fn search(
    http: OwnedNangoHttpClient,
    query: CrmContactQuery,
    limit: usize,
) -> BoxFuture<'static, Result<Vec<CrmContact>>> {
    Box::pin(async move {
        let (term, fields) = if let Some(email) = &query.email {
            (email.clone(), "&fields=name,email&exact_match=true")
        } else if let Some(name) = &query.name {
            (name.clone(), "")
        } else {
            return Ok(Vec::new());
        };

        let path = format!(
            "/v1/persons/search?term={}{}&limit={}",
            urlencoding::encode(&term),
            fields,
            limit.min(500),
        );

        let response = http
            .into_proxy()
            .get(path)
            .map_err(|e| CrmError::Provider(e.to_string()))?
            .send()
            .await
            .map_err(|e| CrmError::Provider(e.to_string()))?
            .error_for_status()
            .map_err(|e| CrmError::Provider(e.to_string()))?;
        let body: Value = response
            .json()
            .await
            .map_err(|e| CrmError::Provider(e.to_string()))?;

        let contacts = body["data"]["items"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|hit| hit.get("item"))
            .map(|item| contact_from_item(item, query.email.as_deref()))
            .collect();
        Ok(contacts)
    })
}

fn text(record: &Value, key: &str) -> Option<String> {
    record
        .get(key)
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|value| !value.is_empty())
        .map(str::to_string)
}

fn entry_values(record: &Value, key: &str) -> Vec<String> {
    record
        .get(key)
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(|entry| {
            entry
                .as_str()
                .or_else(|| entry.get("value").and_then(Value::as_str))
        })
        .map(str::trim)
        .filter(|value| !value.is_empty())
        .map(str::to_string)
        .collect()
}

fn first_entry(record: &Value, key: &str) -> Option<String> {
    entry_values(record, key).into_iter().next()
}

fn select_email(item: &Value, requested_email: Option<&str>) -> Option<String> {
    let mut candidates = Vec::new();
    if let Some(primary) = text(item, "primary_email") {
        candidates.push(primary);
    }
    candidates.extend(entry_values(item, "emails"));

    if let Some(target) = requested_email.map(str::trim).filter(|s| !s.is_empty())
        && let Some(matched) = candidates
            .iter()
            .find(|candidate| candidate.eq_ignore_ascii_case(target))
    {
        return Some(matched.clone());
    }
    candidates.into_iter().next()
}

fn contact_from_item(item: &Value, requested_email: Option<&str>) -> CrmContact {
    CrmContact {
        id: item
            .get("id")
            .and_then(Value::as_i64)
            .map(|id| id.to_string()),
        name: text(item, "name"),
        email: select_email(item, requested_email),
        company_name: item
            .get("organization")
            .filter(|org| !org.is_null())
            .and_then(|org| text(org, "name")),
        job_title: None,
        phone: first_entry(item, "phones"),
        linkedin_url: None,
        url: None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn maps_a_search_item() {
        let item = json!({
            "id": 12,
            "name": "Jane Doe",
            "primary_email": "jane@acme.com",
            "emails": [{"value": "jane@acme.com", "primary": true}],
            "phones": [{"value": "+1 555 0100", "primary": true}],
            "organization": {"id": 5, "name": "Acme"},
        });
        let contact = contact_from_item(&item, None);
        assert_eq!(contact.id.as_deref(), Some("12"));
        assert_eq!(contact.name.as_deref(), Some("Jane Doe"));
        assert_eq!(contact.email.as_deref(), Some("jane@acme.com"));
        assert_eq!(contact.company_name.as_deref(), Some("Acme"));
        assert_eq!(contact.phone.as_deref(), Some("+1 555 0100"));
    }

    #[test]
    fn falls_back_to_the_first_email_entry() {
        let item = json!({
            "id": 7,
            "name": "Bob",
            "primary_email": null,
            "emails": [{"value": ""}, {"value": "bob@corp.io"}],
        });
        let contact = contact_from_item(&item, None);
        assert_eq!(contact.email.as_deref(), Some("bob@corp.io"));
    }

    #[test]
    fn selects_matching_secondary_and_string_array_email() {
        let item = json!({
            "id": 8,
            "name": "Alice",
            "primary_email": "alice@primary.io",
            "emails": ["alice@primary.io", "alice@secondary.io"],
            "phones": ["+1 555 0199"],
        });
        let contact = contact_from_item(&item, Some("ALICE@SECONDARY.IO"));
        assert_eq!(contact.email.as_deref(), Some("alice@secondary.io"));
        assert_eq!(contact.phone.as_deref(), Some("+1 555 0199"));
    }
}
