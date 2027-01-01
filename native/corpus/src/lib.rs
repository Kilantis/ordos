mod tokenizer;

use serde_json::{json, Value};
use std::ffi::{c_char, CStr, CString};
use std::panic::{catch_unwind, AssertUnwindSafe};
use tokenizer::Tokens;

const _: () = {
    fn shared<T: Send + Sync>() {}
    let _ = shared::<Tokens>;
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
    config: *const c_char,
    error: *mut *mut c_char,
) -> *mut Tokens {
    let result = guarded(|| Tokens::open(input(config)?));
    match result {
        Ok(tokens) => Box::into_raw(Box::new(tokens)),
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
    tokens: *const Tokens,
    request: *const c_char,
) -> *mut c_char {
    let result = guarded(|| {
        let tokens = tokens.as_ref().ok_or("closed tokenizer")?;
        tokens.call(input(request)?)
    });
    returned(match result {
        Ok(value) => json!({"result": value}),
        Err(error) => json!({"error": error}),
    })
}

#[no_mangle]
pub unsafe extern "C" fn ordos_corpus_close(tokens: *mut Tokens) -> *mut c_char {
    let result = guarded(|| {
        if !tokens.is_null() {
            drop(Box::from_raw(tokens));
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
