use std::collections::{HashMap, HashSet};

use sqlx::SqlitePool;

use crate::DependencyTarget;
use crate::schema::{CatalogStore, DependencyResolutionError};

/// # Safety
///
/// `sql` is interpolated into `format!("EXPLAIN QUERY PLAN {sql}")` and executed directly.
/// Only pass SQL from trusted code, never user input.
pub async fn extract_dependencies(
    pool: &SqlitePool,
    sql: &str,
) -> Result<HashSet<DependencyTarget>, DependencyResolutionError> {
    CatalogStore::default().analyze_query(pool, sql).await
}

pub(crate) fn parse_table_from_detail(detail: &str) -> Option<&str> {
    let trimmed = detail.trim();
    let rest = trimmed
        .strip_prefix("SCAN ")
        .or_else(|| trimmed.strip_prefix("SEARCH "))?;
    rest.split_whitespace().next()
}

pub(crate) fn normalize_identifier(token: &str) -> String {
    let token = token.trim_matches(|c: char| matches!(c, ',' | ')' | ';' | '('));
    let token = token.rsplit('.').next().unwrap_or(token);
    strip_identifier_quotes(token).to_string()
}

pub(crate) fn strip_identifier_quotes(token: &str) -> &str {
    if token.len() >= 2 {
        if (token.starts_with('"') && token.ends_with('"'))
            || (token.starts_with('`') && token.ends_with('`'))
            || (token.starts_with('[') && token.ends_with(']'))
        {
            return &token[1..token.len() - 1];
        }
    }

    token
}

pub(crate) fn build_alias_map(
    sql: &str,
    lower_to_canonical: &HashMap<String, String>,
) -> HashMap<String, String> {
    let mut map = HashMap::new();
    let padded = sql.replace(',', " , ");
    let upper = padded.to_uppercase();
    let tokens: Vec<&str> = padded.split_whitespace().collect();
    let upper_tokens: Vec<&str> = upper.split_whitespace().collect();

    let mut in_from_list = false;
    let mut i = 0;
    while i < tokens.len() {
        let upper_tok = upper_tokens[i];
        if upper_tok == "FROM" {
            in_from_list = true;
            record_table_alias(&tokens, &upper_tokens, i + 1, lower_to_canonical, &mut map);
        } else if upper_tok == "," && in_from_list {
            record_table_alias(&tokens, &upper_tokens, i + 1, lower_to_canonical, &mut map);
        } else if matches!(
            upper_tok,
            "WHERE" | "GROUP" | "ORDER" | "HAVING" | "LIMIT" | "UNION" | "EXCEPT" | "INTERSECT"
        ) {
            in_from_list = false;
        } else if let Some(table_idx) = join_table_reference_index(&upper_tokens, i) {
            in_from_list = false;
            record_table_alias(
                &tokens,
                &upper_tokens,
                table_idx,
                lower_to_canonical,
                &mut map,
            );
        }
        i += 1;
    }
    map
}

fn record_table_alias(
    tokens: &[&str],
    upper_tokens: &[&str],
    table_idx: usize,
    lower_to_canonical: &HashMap<String, String>,
    map: &mut HashMap<String, String>,
) {
    if table_idx >= tokens.len() {
        return;
    }
    let raw_object = normalize_identifier(tokens[table_idx]).to_ascii_lowercase();
    let Some(canonical) = lower_to_canonical.get(&raw_object) else {
        return;
    };
    let alias_idx = alias_token_index(upper_tokens, table_idx);
    if alias_idx < tokens.len() && tokens[alias_idx] != "," {
        let alias = normalize_identifier(tokens[alias_idx]).to_ascii_lowercase();
        if !alias.is_empty()
            && !is_alias_stop_word(&alias)
            && !lower_to_canonical.contains_key(&alias)
        {
            map.insert(alias, canonical.clone());
        }
    }
}

fn join_table_reference_index(upper_tokens: &[&str], index: usize) -> Option<usize> {
    if index >= upper_tokens.len() {
        return None;
    }

    if upper_tokens[index] == "JOIN" {
        return Some(index + 1);
    }

    if matches!(upper_tokens[index], "INNER" | "LEFT" | "RIGHT" | "CROSS")
        && upper_tokens.get(index + 1) == Some(&"JOIN")
    {
        return Some(index + 2);
    }

    if matches!(upper_tokens[index], "LEFT" | "RIGHT")
        && upper_tokens.get(index + 1) == Some(&"OUTER")
        && upper_tokens.get(index + 2) == Some(&"JOIN")
    {
        return Some(index + 3);
    }

    None
}

fn alias_token_index(upper_tokens: &[&str], table_idx: usize) -> usize {
    if upper_tokens.get(table_idx + 1) == Some(&"AS") {
        table_idx + 2
    } else {
        table_idx + 1
    }
}

fn is_alias_stop_word(alias: &str) -> bool {
    matches!(
        alias.to_uppercase().as_str(),
        "ON" | "WHERE"
            | "SET"
            | "JOIN"
            | "INNER"
            | "LEFT"
            | "RIGHT"
            | "CROSS"
            | "ORDER"
            | "GROUP"
            | "HAVING"
            | "LIMIT"
            | "UNION"
            | "EXCEPT"
            | "INTERSECT"
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    const LIVE_QUERY_TEST_MIGRATION_STEPS: &[anlg_db_migrate::MigrationStep] =
        &[anlg_db_migrate::MigrationStep {
            id: "20260415000000_live_query_test_schema",
            scope: anlg_db_migrate::MigrationScope::Plain,
            sql: include_str!("../tests/common/live_query_test_schema.sql"),
        }];

    fn live_query_test_schema() -> anlg_db_migrate::DbSchema {
        anlg_db_migrate::DbSchema {
            steps: LIVE_QUERY_TEST_MIGRATION_STEPS,
            validate_cloudsync_table: |_| false,
        }
    }

    async fn test_db() -> anlg_db_core::Db {
        let db = anlg_db_core::Db::connect_memory_plain().await.unwrap();
        anlg_db_migrate::migrate(&db, live_query_test_schema())
            .await
            .unwrap();
        db
    }

    #[tokio::test]
    async fn extracts_dependency_targets() {
        let db = test_db().await;
        let cases = [
            (
                "SELECT id FROM daily_notes WHERE id = ?",
                &[][..],
                HashSet::from([DependencyTarget::Table("daily_notes".to_string())]),
            ),
            (
                "SELECT ds.id FROM daily_summaries ds JOIN daily_notes dn ON ds.daily_note_id = dn.id",
                &[][..],
                HashSet::from([
                    DependencyTarget::Table("daily_summaries".to_string()),
                    DependencyTarget::Table("daily_notes".to_string()),
                ]),
            ),
            (
                "SELECT dn.id FROM daily_notes AS dn WHERE dn.date = '2026-04-11'",
                &[][..],
                HashSet::from([DependencyTarget::Table("daily_notes".to_string())]),
            ),
            (
                "SELECT id FROM daily_notes \
                 WHERE EXISTS ( \
                   SELECT 1 FROM daily_summaries \
                   WHERE daily_summaries.daily_note_id = daily_notes.id \
                 )",
                &[][..],
                HashSet::from([
                    DependencyTarget::Table("daily_notes".to_string()),
                    DependencyTarget::Table("daily_summaries".to_string()),
                ]),
            ),
            (
                r#"SELECT "dn".id FROM "daily_notes" AS "dn" WHERE "dn".date = '2026-04-11'"#,
                &[][..],
                HashSet::from([DependencyTarget::Table("daily_notes".to_string())]),
            ),
            (
                "SELECT [dn].id FROM [daily_notes] AS [dn] WHERE [dn].date = '2026-04-11'",
                &[][..],
                HashSet::from([DependencyTarget::Table("daily_notes".to_string())]),
            ),
            (
                "SELECT dn.id FROM main.daily_notes dn WHERE dn.date = '2026-04-11'",
                &[][..],
                HashSet::from([DependencyTarget::Table("daily_notes".to_string())]),
            ),
            (
                "SELECT id FROM notes_view WHERE body IS NOT NULL",
                &[
                    "CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)",
                    "CREATE VIEW notes_view AS SELECT id, body FROM notes",
                ][..],
                HashSet::from([DependencyTarget::Table("notes".to_string())]),
            ),
            (
                "SELECT rowid, title FROM docs_fts WHERE docs_fts MATCH 'hello'",
                &["CREATE VIRTUAL TABLE docs_fts USING fts5(title, body)"][..],
                HashSet::from([DependencyTarget::VirtualTable("docs_fts".to_string())]),
            ),
        ];

        for (sql, setup_ddl, expected_targets) in cases {
            for ddl in setup_ddl {
                sqlx::query(*ddl).execute(db.pool()).await.unwrap();
            }
            let targets = extract_dependencies(db.pool(), sql).await.unwrap();
            assert_eq!(targets, expected_targets, "{sql}");
        }
    }

    #[tokio::test]
    async fn non_reactive_queries_report_errors() {
        let db = anlg_db_core::Db::connect_memory_plain().await.unwrap();
        let error = extract_dependencies(db.pool(), "SELECT 1")
            .await
            .unwrap_err();

        assert!(matches!(
            error,
            DependencyResolutionError::EmptyDependencySet
        ));
        sqlx::query("CREATE VIRTUAL TABLE docs_rtree USING rtree(id, min_x, max_x)")
            .execute(db.pool())
            .await
            .unwrap();

        let error = extract_dependencies(db.pool(), "SELECT id FROM docs_rtree")
            .await
            .unwrap_err();

        assert!(matches!(
            error,
            DependencyResolutionError::UnsupportedObject { .. }
        ));
    }
}
