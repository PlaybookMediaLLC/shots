use async_trait::async_trait;
use serde::{Deserialize, Serialize};
use shuttle_service::{CustomError, Error, IntoResource, ResourceFactory, ResourceInputBuilder};

pub use clova;
use clova::{Client, Config as ClovaConfig};

#[derive(Default, Serialize)]
pub struct Clova {
    api_key: Option<String>,
}

impl Clova {
    pub fn api_key(mut self, api_key: &str) -> Self {
        self.api_key = Some(api_key.to_string());
        self
    }
}

#[derive(Serialize, Deserialize)]
pub struct Config {
    api_key: String,
}

#[async_trait]
impl ResourceInputBuilder for Clova {
    type Input = Config;
    type Output = Config;

    async fn build(self, _factory: &ResourceFactory) -> Result<Self::Input, Error> {
        let api_key = self
            .api_key
            .ok_or(Error::Custom(CustomError::msg("Clova API key required")))?;

        Ok(Config { api_key })
    }
}

#[async_trait]
impl IntoResource<clova::Client> for Config {
    async fn into_resource(self) -> Result<clova::Client, Error> {
        let config =
            ClovaConfig::from_key_and_language(&self.api_key, clova::interface::Language::Korean);
        let client = Client::new(config)
            .await
            .map_err(|e| Error::Custom(CustomError::msg(e.to_string())))?;

        Ok(client)
    }
}
