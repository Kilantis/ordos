use serde::Deserialize;
use serde_json::{json, Value};
use tokenizers::Tokenizer;

pub struct Tokens(Tokenizer);

impl Tokens {
    pub fn open(config: Value) -> Result<Self, String> {
        #[derive(Deserialize)]
        struct Config {
            path: String,
        }
        let config: Config = serde_json::from_value(config).map_err(|e| e.to_string())?;
        let mut tokenizer = Tokenizer::from_file(config.path).map_err(|e| e.to_string())?;
        tokenizer.with_truncation(None).map_err(|e| e.to_string())?;
        tokenizer.with_padding(None);
        Ok(Self(tokenizer))
    }

    pub fn call(&self, request: Value) -> Result<Value, String> {
        #[derive(Deserialize)]
        struct Request {
            text: String,
            max_tokens: usize,
            offsets: bool,
        }
        let request: Request = serde_json::from_value(request).map_err(|e| e.to_string())?;
        if request.text.len() > 16 * 1024 || !(1..=4096).contains(&request.max_tokens) {
            return Err("invalid tokenizer input budget".into());
        }
        let encoded = self
            .0
            .encode(request.text, true)
            .map_err(|e| e.to_string())?;
        if encoded.len() > request.max_tokens {
            return Ok(json!({"tokens": encoded.len()}));
        }
        if request.offsets {
            return Ok(json!({"tokens": encoded.len(), "offsets": encoded.get_offsets()}));
        }
        Ok(json!({"tokens": encoded.len(), "ids": encoded.get_ids(),
            "mask": encoded.get_attention_mask(), "types": encoded.get_type_ids()}))
    }
}
