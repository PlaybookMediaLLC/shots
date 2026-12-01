use std::path::Path;
use tauri_plugin_opener::OpenerExt;

pub struct Opener2<'a, R: tauri::Runtime, M: tauri::Manager<R>> {
    manager: &'a M,
    _runtime: std::marker::PhantomData<fn() -> R>,
}

fn is_allowed_open_url(url: &str) -> bool {
    let trimmed = url.trim();
    if trimmed.contains('\0') || trimmed.contains('\r') || trimmed.contains('\n') {
        return false;
    }
    let lower = trimmed.to_ascii_lowercase();
    lower.starts_with("https://") || lower.starts_with("http://") || lower.starts_with("mailto:")
}

fn is_safe_open_path(path: &str) -> bool {
    if path.is_empty() || path.contains('\0') || path.starts_with("\\\\") || path.starts_with("//")
    {
        return false;
    }
    let lower_ext = Path::new(path)
        .extension()
        .and_then(|e| e.to_str())
        .map(|e| e.to_ascii_lowercase());
    !matches!(
        lower_ext.as_deref(),
        Some(
            "app"
                | "bat"
                | "cmd"
                | "com"
                | "command"
                | "cpl"
                | "exe"
                | "hta"
                | "jar"
                | "js"
                | "jse"
                | "lnk"
                | "msi"
                | "pkg"
                | "ps1"
                | "scr"
                | "sh"
                | "vbs"
                | "vbe"
                | "wsf"
        )
    )
}

impl<'a, R: tauri::Runtime, M: tauri::Manager<R>> Opener2<'a, R, M> {
    pub fn open_url(&self, url: &str, with: Option<&str>) -> crate::Result<()> {
        if !is_allowed_open_url(url) {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidInput,
                "unsupported URL scheme",
            )
            .into());
        }
        if with.is_some() {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidInput,
                "custom open_with handler is not permitted",
            )
            .into());
        }
        self.manager.opener().open_url(url, None::<&str>)?;
        Ok(())
    }

    pub fn open_path(&self, path: &str, with: Option<&str>) -> crate::Result<()> {
        if !is_safe_open_path(path) {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidInput,
                "path is not permitted to be opened",
            )
            .into());
        }
        if with.is_some() {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidInput,
                "custom open_with handler is not permitted",
            )
            .into());
        }
        self.manager.opener().open_path(path, None::<&str>)?;
        Ok(())
    }

    pub fn reveal_item_in_dir<P: AsRef<Path>>(&self, path: P) -> crate::Result<()> {
        self.manager.opener().reveal_item_in_dir(path)?;
        Ok(())
    }
}

pub trait Opener2PluginExt<R: tauri::Runtime> {
    fn opener2(&self) -> Opener2<'_, R, Self>
    where
        Self: tauri::Manager<R> + Sized;
}

impl<R: tauri::Runtime, T: tauri::Manager<R>> Opener2PluginExt<R> for T {
    fn opener2(&self) -> Opener2<'_, R, Self>
    where
        Self: Sized,
    {
        Opener2 {
            manager: self,
            _runtime: std::marker::PhantomData,
        }
    }
}
