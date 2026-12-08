mod edge;
mod tokenizer;

use serde_json::{json, Value};
use std::ffi::{c_char, CStr, CString};
use std::panic::{catch_unwind, AssertUnwindSafe};

pub enum Engine {
    Edge(edge::Index),
    Tokenizer(tokenizer::Tokens),
}

const _: () = {
    fn shared<T: Send + Sync>() {}
    let _ = shared::<Engine>;
};

fn returned(value: Value) -> *mut c_char {
    // JSON escapes interior NUL bytes.
    CString::new(value.to_string()).unwrap().into_raw()
}

unsafe fn input(value: *const c_char) -> Result<Value, String> {
    if value.is_null() {
        return Err("null request".into());
    }
    serde_json::from_slice(CStr::from_ptr(value).to_bytes()).map_err(|e| e.to_string())
}

fn guarded<T>(call: impl FnOnce() -> Result<T, String>) -> Result<T, String> {
    catch_unwind(AssertUnwindSafe(call)).map_err(|_| "native panic".to_string())?
}

// Calls are synchronous and never retain caller-owned buffers. Go serializes Close
// against active calls; each returned string is owned by the caller until free.
#[no_mangle]
pub unsafe extern "C" fn ordos_corpus_open(
    kind: u32,
    config: *const c_char,
    error: *mut *mut c_char,
) -> *mut Engine {
    let result = guarded(|| {
        let config = input(config)?;
        match kind {
            1 => edge::Index::open(config).map(Engine::Edge),
            2 => tokenizer::Tokens::open(config).map(Engine::Tokenizer),
            _ => Err("unknown engine".into()),
        }
    });
    match result {
        Ok(engine) => Box::into_raw(Box::new(engine)),
        Err(e) => {
            if !error.is_null() {
                *error = returned(json!({"error": e}));
            }
            std::ptr::null_mut()
        }
    }
}

#[no_mangle]
pub unsafe extern "C" fn ordos_corpus_call(
    engine: *const Engine,
    request: *const c_char,
) -> *mut c_char {
    let result = guarded(|| {
        let engine = engine.as_ref().ok_or("closed engine")?;
        let request = input(request)?;
        match engine {
            Engine::Edge(e) => e.call(request),
            Engine::Tokenizer(t) => t.call(request),
        }
    });
    returned(match result {
        Ok(value) => json!({"result": value}),
        Err(error) => json!({"error": error}),
    })
}

#[no_mangle]
pub unsafe extern "C" fn ordos_corpus_close(engine: *mut Engine) -> *mut c_char {
    let result = guarded(|| {
        if !engine.is_null() {
            drop(Box::from_raw(engine));
        }
        Ok(())
    });
    returned(match result {
        Ok(()) => json!({"result": null}),
        Err(error) => json!({"error": error}),
    })
}

#[no_mangle]
pub unsafe extern "C" fn ordos_corpus_free(value: *mut c_char) {
    if !value.is_null() {
        drop(CString::from_raw(value));
    }
}
