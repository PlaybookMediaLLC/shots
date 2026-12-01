use markdown::mdast;
use serde_json::{Value, json};

pub fn md_to_tiptap_json(md: &str) -> Result<Value, String> {
    let mdast = markdown::to_mdast(md, &markdown::ParseOptions::gfm())
        .map_err(|e| format!("Failed to parse markdown: {}", e))?;
    Ok(mdast_to_tiptap(&mdast))
}

fn mdast_to_tiptap(node: &mdast::Node) -> Value {
    match node {
        mdast::Node::Root(root) => {
            let content: Vec<Value> = root
                .children
                .iter()
                .filter_map(convert_block_node)
                .collect();
            json!({
                "type": "doc",
                "content": content
            })
        }
        _ => json!({
            "type": "doc",
            "content": []
        }),
    }
}

fn convert_block_node(node: &mdast::Node) -> Option<Value> {
    match node {
        mdast::Node::Paragraph(p) => Some(convert_paragraph(p)),
        mdast::Node::Heading(h) => Some(convert_heading(h)),
        mdast::Node::List(l) => Some(convert_list(l)),
        mdast::Node::Code(c) => Some(convert_code_block(c)),
        mdast::Node::Blockquote(b) => Some(convert_blockquote(b)),
        mdast::Node::ThematicBreak(_) => Some(json!({ "type": "horizontalRule" })),
        mdast::Node::Image(img) => Some(convert_image(img)),
        mdast::Node::Html(h) => convert_html_mention(&h.value),
        mdast::Node::Table(table) => convert_table(table),
        _ => None,
    }
}

fn convert_table(table: &mdast::Table) -> Option<Value> {
    let mut content: Vec<Value> = Vec::new();
    for (row_idx, row_node) in table.children.iter().enumerate() {
        let mdast::Node::TableRow(row) = row_node else {
            continue;
        };
        if row_idx > 0 && !content.is_empty() {
            content.push(json!({ "type": "hardBreak" }));
        }
        for (cell_idx, cell_node) in row.children.iter().enumerate() {
            let mdast::Node::TableCell(cell) = cell_node else {
                continue;
            };
            if cell_idx > 0 {
                content.push(json!({ "type": "text", "text": " | " }));
            }
            content.extend(convert_inline_nodes(&cell.children));
        }
    }
    if content.is_empty() {
        None
    } else {
        Some(json!({
            "type": "paragraph",
            "content": content
        }))
    }
}

fn convert_paragraph(p: &mdast::Paragraph) -> Value {
    let content = convert_inline_nodes(&p.children);
    if content.is_empty() {
        json!({ "type": "paragraph" })
    } else {
        json!({
            "type": "paragraph",
            "content": content
        })
    }
}

fn convert_heading(h: &mdast::Heading) -> Value {
    let content = convert_inline_nodes(&h.children);
    let mut result = json!({
        "type": "heading",
        "attrs": { "level": h.depth }
    });
    if !content.is_empty() {
        result["content"] = json!(content);
    }
    result
}

fn convert_list(l: &mdast::List) -> Value {
    let has_checked = l
        .children
        .iter()
        .any(|child| matches!(child, mdast::Node::ListItem(item) if item.checked.is_some()));

    if has_checked {
        let content: Vec<Value> = l
            .children
            .iter()
            .filter_map(|child| {
                if let mdast::Node::ListItem(item) = child {
                    Some(convert_task_item(item))
                } else {
                    None
                }
            })
            .collect();
        json!({
            "type": "taskList",
            "content": content
        })
    } else if l.ordered {
        let content: Vec<Value> = l
            .children
            .iter()
            .filter_map(|child| {
                if let mdast::Node::ListItem(item) = child {
                    Some(convert_list_item(item))
                } else {
                    None
                }
            })
            .collect();
        let mut result = json!({
            "type": "orderedList",
            "content": content
        });
        if let Some(start) = l.start {
            result["attrs"] = json!({ "start": start });
        }
        result
    } else {
        let content: Vec<Value> = l
            .children
            .iter()
            .filter_map(|child| {
                if let mdast::Node::ListItem(item) = child {
                    Some(convert_list_item(item))
                } else {
                    None
                }
            })
            .collect();
        json!({
            "type": "bulletList",
            "content": content
        })
    }
}

fn ensure_starts_with_paragraph(content: Vec<Value>) -> Vec<Value> {
    if content.is_empty() {
        return vec![json!({ "type": "paragraph" })];
    }

    let first_is_paragraph = content
        .first()
        .and_then(|v| v.get("type"))
        .and_then(|t| t.as_str())
        .map(|t| t == "paragraph")
        .unwrap_or(false);

    if first_is_paragraph {
        content
    } else {
        let mut result = vec![json!({ "type": "paragraph" })];
        result.extend(content);
        result
    }
}

fn convert_list_item(item: &mdast::ListItem) -> Value {
    let content: Vec<Value> = item
        .children
        .iter()
        .filter_map(convert_block_node)
        .collect();

    let content = ensure_starts_with_paragraph(content);

    json!({
        "type": "listItem",
        "content": content
    })
}

fn convert_task_item(item: &mdast::ListItem) -> Value {
    let content: Vec<Value> = item
        .children
        .iter()
        .filter_map(convert_block_node)
        .collect();

    let content = ensure_starts_with_paragraph(content);

    json!({
        "type": "taskItem",
        "attrs": { "checked": item.checked.unwrap_or(false) },
        "content": content
    })
}

fn convert_code_block(c: &mdast::Code) -> Value {
    let mut result = json!({
        "type": "codeBlock"
    });
    if let Some(lang) = &c.lang {
        result["attrs"] = json!({ "language": lang });
    }
    if !c.value.is_empty() {
        result["content"] = json!([{ "type": "text", "text": c.value }]);
    }
    result
}

fn convert_blockquote(b: &mdast::Blockquote) -> Value {
    let content: Vec<Value> = b.children.iter().filter_map(convert_block_node).collect();
    json!({
        "type": "blockquote",
        "content": content
    })
}

fn convert_image(img: &mdast::Image) -> Value {
    let mut attrs = json!({ "src": img.url });
    if !img.alt.is_empty() {
        attrs["alt"] = json!(img.alt);
    }
    if let Some(title) = &img.title {
        attrs["title"] = json!(title);
    }
    json!({
        "type": "image",
        "attrs": attrs
    })
}

fn convert_inline_nodes(nodes: &[mdast::Node]) -> Vec<Value> {
    let mut out = Vec::new();
    collect_inline_nodes(nodes, &[], &mut out);
    out
}

fn collect_inline_nodes(nodes: &[mdast::Node], marks: &[Value], out: &mut Vec<Value>) {
    for node in nodes {
        match node {
            mdast::Node::Text(t) => {
                if !t.value.is_empty() {
                    out.push(make_text_node(&t.value, marks));
                }
            }
            mdast::Node::Strong(s) => {
                let mut next = marks.to_vec();
                next.push(json!({ "type": "bold" }));
                collect_inline_nodes(&s.children, &next, out);
            }
            mdast::Node::Emphasis(e) => {
                let mut next = marks.to_vec();
                next.push(json!({ "type": "italic" }));
                collect_inline_nodes(&e.children, &next, out);
            }
            mdast::Node::Delete(d) => {
                let mut next = marks.to_vec();
                next.push(json!({ "type": "strike" }));
                collect_inline_nodes(&d.children, &next, out);
            }
            mdast::Node::InlineCode(c) => {
                if !c.value.is_empty() {
                    let mut next = marks.to_vec();
                    next.push(json!({ "type": "code" }));
                    out.push(make_text_node(&c.value, &next));
                }
            }
            mdast::Node::Link(l) => {
                let mut link_attrs = json!({ "href": l.url });
                if let Some(title) = &l.title {
                    link_attrs["title"] = json!(title);
                }
                let mut next = marks.to_vec();
                next.push(json!({ "type": "link", "attrs": link_attrs }));
                collect_inline_nodes(&l.children, &next, out);
            }
            mdast::Node::Break(_) => out.push(json!({ "type": "hardBreak" })),
            mdast::Node::Image(img) => out.push(convert_image(img)),
            mdast::Node::Html(h) => {
                if let Some(mention) = convert_html_mention(&h.value) {
                    out.push(mention);
                }
            }
            _ => {}
        }
    }
}

fn make_text_node(text: &str, marks: &[Value]) -> Value {
    let sanitized = sanitize_marks(marks.to_vec());
    if sanitized.is_empty() {
        json!({ "type": "text", "text": text })
    } else {
        json!({
            "type": "text",
            "text": text,
            "marks": sanitized
        })
    }
}

/// The `code` mark has `excludes: "_"` in TipTap, meaning it excludes all other marks.
/// When `code` is present, strip all other marks to match ProseMirror's schema rules.
fn sanitize_marks(marks: Vec<Value>) -> Vec<Value> {
    let has_code = marks
        .iter()
        .any(|m| m.get("type").and_then(|t| t.as_str()) == Some("code"));

    if has_code {
        vec![json!({ "type": "code" })]
    } else {
        marks
    }
}

fn convert_html_mention(html: &str) -> Option<Value> {
    let trimmed = html.trim();
    if !trimmed.starts_with("<mention ") {
        return None;
    }

    let id = extract_attr(trimmed, "data-id");
    let typ = extract_attr(trimmed, "data-type");
    let label = extract_attr(trimmed, "data-label");

    Some(json!({
        "type": "mention-@",
        "attrs": { "id": id, "type": typ, "label": label }
    }))
}

fn extract_attr(html: &str, attr_name: &str) -> String {
    let pattern = format!("{}=\"", attr_name);
    let Some(start) = html.find(&pattern) else {
        return String::new();
    };
    let value_start = start + pattern.len();
    let rest = &html[value_start..];
    let end = rest.find('"').unwrap_or(rest.len());
    rest[..end]
        .replace("&quot;", "\"")
        .replace("&lt;", "<")
        .replace("&gt;", ">")
        .replace("&amp;", "&")
}
