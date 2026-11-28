use std::path::Path;

use crate::{Error, ExportInput};

pub fn export_pdf(path: impl AsRef<Path>, input: impl Into<ExportInput>) -> Result<(), Error> {
    let path = path.as_ref();
    let input = input.into();
    let typst_content = crate::typst::build_typst_content(&input);
    let pdf_bytes = crate::typst::compile_to_pdf(&typst_content)?;
    let parent = path.parent().unwrap_or_else(|| Path::new("."));
    let filename = path
        .file_name()
        .and_then(|name| name.to_str())
        .unwrap_or("export.pdf");
    let tmp_path = parent.join(format!(".{filename}.{}.tmp", std::process::id()));
    std::fs::write(&tmp_path, pdf_bytes)?;
    if let Err(err) = std::fs::rename(&tmp_path, path) {
        let _ = std::fs::remove_file(&tmp_path);
        return Err(err.into());
    }
    Ok(())
}
