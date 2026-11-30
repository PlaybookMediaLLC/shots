use std::path::PathBuf;

use crate::ExportPluginExt;

#[tauri::command]
#[specta::specta]
pub(crate) async fn export<R: tauri::Runtime>(
    app: tauri::AppHandle<R>,
    path: PathBuf,
    input: crate::ExportInput,
) -> Result<(), String> {
    if path
        .components()
        .any(|component| matches!(component, std::path::Component::ParentDir))
    {
        return Err("Export path must not contain parent directory traversal".to_string());
    }
    if !path
        .extension()
        .and_then(|ext| ext.to_str())
        .is_some_and(|ext| ext.eq_ignore_ascii_case("pdf"))
    {
        return Err("Export path must have a .pdf extension".to_string());
    }
    tokio::task::spawn_blocking(move || app.export().export_pdf(&path, input))
        .await
        .map_err(|e| e.to_string())?
        .map_err(|e| e.to_string())
}
