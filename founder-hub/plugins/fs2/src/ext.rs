use std::path::{Component, Path, PathBuf};

use tauri_plugin_settings::SettingsPluginExt;

fn lexical_normalize(path: &Path) -> Option<PathBuf> {
    let mut clean = PathBuf::new();
    for component in path.components() {
        match component {
            Component::CurDir => {}
            Component::ParentDir => {
                if !clean.pop() {
                    return None;
                }
            }
            other => clean.push(other.as_os_str()),
        }
    }
    Some(clean)
}

fn normalize_path_inside_base(
    base: &Path,
    path: &Path,
    follow_final_symlink: bool,
) -> Result<PathBuf, crate::Error> {
    let resolved = if path.is_absolute() {
        path.to_path_buf()
    } else {
        base.join(path)
    };

    let lexical = lexical_normalize(&resolved)
        .ok_or_else(|| crate::Error::PathForbidden(resolved.clone()))?;
    let canonical_base = base.canonicalize().unwrap_or_else(|_| base.to_path_buf());

    let (target_to_canonicalize, final_name) = if !follow_final_symlink {
        let Some(parent) = lexical.parent() else {
            return Err(crate::Error::PathForbidden(resolved));
        };
        let Some(name) = lexical.file_name() else {
            return Err(crate::Error::PathForbidden(resolved));
        };
        (parent.to_path_buf(), Some(name.to_os_string()))
    } else {
        (lexical.clone(), None)
    };

    let mut existing = target_to_canonicalize.as_path();
    let mut suffix = Vec::new();
    while !existing.exists() {
        let Some(name) = existing.file_name() else {
            break;
        };
        suffix.push(name.to_os_string());
        match existing.parent() {
            Some(parent) => existing = parent,
            None => break,
        }
    }

    let mut normalized = if existing.exists() {
        existing.canonicalize()?
    } else {
        existing.to_path_buf()
    };

    for segment in suffix.into_iter().rev() {
        normalized.push(segment);
    }
    if let Some(name) = final_name {
        normalized.push(name);
    }

    if normalized.starts_with(&canonical_base) {
        Ok(normalized)
    } else {
        Err(crate::Error::PathForbidden(resolved))
    }
}

pub struct Fs2<'a, R: tauri::Runtime, M: tauri::Manager<R>> {
    manager: &'a M,
    _runtime: std::marker::PhantomData<fn() -> R>,
}

impl<'a, R: tauri::Runtime, M: tauri::Manager<R>> Fs2<'a, R, M> {
    fn base(&self) -> Result<PathBuf, crate::Error> {
        self.manager
            .settings()
            .vault_base()
            .map(|p| p.into_std_path_buf())
            .map_err(|e| crate::Error::Path(e.to_string()))
    }

    fn validate_path(&self, path: &Path) -> Result<PathBuf, crate::Error> {
        let base = self.base()?;
        normalize_path_inside_base(&base, path, true)
    }

    pub fn read_text_file(&self, path: &Path) -> Result<String, crate::Error> {
        let validated_path = self.validate_path(path)?;
        let content = std::fs::read_to_string(&validated_path)?;
        Ok(content)
    }

    pub fn write_text_file(&self, path: &Path, content: &str) -> Result<(), crate::Error> {
        let validated_path = self.validate_path(path)?;
        let parent = validated_path
            .parent()
            .ok_or_else(|| crate::Error::Path("invalid path: no parent directory".to_string()))?;
        std::fs::create_dir_all(parent)?;
        let file_name = validated_path
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("file");
        let tmp_path = parent.join(format!(".{file_name}.{}.tmp", std::process::id()));
        std::fs::write(&tmp_path, content)?;
        if let Err(err) = std::fs::rename(&tmp_path, &validated_path) {
            let _ = std::fs::remove_file(&tmp_path);
            return Err(err.into());
        }
        Ok(())
    }

    pub fn remove(&self, path: &Path) -> Result<(), crate::Error> {
        let base = self.base()?;
        let validated_path = normalize_path_inside_base(&base, path, false)?;

        let metadata = match std::fs::symlink_metadata(&validated_path) {
            Ok(metadata) => metadata,
            Err(err) if err.kind() == std::io::ErrorKind::NotFound => return Ok(()),
            Err(err) => return Err(err.into()),
        };

        if metadata.is_dir() {
            std::fs::remove_dir_all(&validated_path)?;
        } else {
            std::fs::remove_file(&validated_path)?;
        }

        Ok(())
    }
}

pub trait Fs2PluginExt<R: tauri::Runtime> {
    fn fs2(&self) -> Fs2<'_, R, Self>
    where
        Self: tauri::Manager<R> + Sized;
}

impl<R: tauri::Runtime, T: tauri::Manager<R>> Fs2PluginExt<R> for T {
    fn fs2(&self) -> Fs2<'_, R, Self>
    where
        Self: Sized,
    {
        Fs2 {
            manager: self,
            _runtime: std::marker::PhantomData,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn normalize_path_rejects_traversal_through_missing_directories() {
        let root = std::env::temp_dir().join(format!("fs2-test-{}", std::process::id()));
        let vault = root.join("vault");
        std::fs::create_dir_all(&vault).unwrap();

        let escaped = vault
            .join("nonexistent")
            .join("..")
            .join("..")
            .join("outside.txt");
        assert!(normalize_path_inside_base(&vault, &escaped, true).is_err());

        let inside = vault.join("nested").join("note.md");
        assert!(normalize_path_inside_base(&vault, &inside, true).is_ok());

        let _ = std::fs::remove_dir_all(&root);
    }
}
