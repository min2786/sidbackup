//! 엔진(SID Backup.exe)과 주고받기. 엔진은 127.0.0.1 에서 토큰으로 확인한다.

use serde_json::Value;
use std::io::{Read, Write};
use std::net::TcpStream;
use std::time::Duration;

#[derive(Clone)]
pub struct Api {
    pub host: String,
    pub token: String,
}

impl Api {
    /// "http://127.0.0.1:1234/#토큰"
    pub fn from_url(u: &str) -> Option<Api> {
        let rest = u.strip_prefix("http://")?;
        let (host, tok) = rest.split_once("/#")?;
        let tok = tok.split('|').next()?;
        if host.is_empty() || tok.is_empty() {
            return None;
        }
        Some(Api {
            host: host.into(),
            token: tok.into(),
        })
    }

    pub fn call(&self, name: &str, body: &Value) -> Result<Value, String> {
        let b = serde_json::to_vec(body).unwrap_or_default();
        let mut s = TcpStream::connect(&self.host)
            .map_err(|_| "SID Backup 엔진에 연결할 수 없습니다".to_string())?;
        let _ = s.set_read_timeout(Some(Duration::from_secs(120)));
        let head = format!(
            "POST /api/{name} HTTP/1.1\r\nHost: {}\r\nX-Sid-Token: {}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
            self.host,
            self.token,
            b.len()
        );
        s.write_all(head.as_bytes())
            .and_then(|_| s.write_all(&b))
            .map_err(|e| e.to_string())?;
        let mut out = Vec::new();
        s.read_to_end(&mut out).map_err(|e| e.to_string())?;
        let i = out
            .windows(4)
            .position(|w| w == b"\r\n\r\n")
            .ok_or("응답이 잘렸습니다")?;
        let head = String::from_utf8_lossy(&out[..i]).to_string();
        let mut body = out[i + 4..].to_vec();
        if head
            .to_ascii_lowercase()
            .contains("transfer-encoding: chunked")
        {
            body = unchunk(&body);
        }
        let code: u32 = head
            .split_whitespace()
            .nth(1)
            .and_then(|c| c.parse().ok())
            .unwrap_or(0);
        let v: Value = serde_json::from_slice(&body).unwrap_or(Value::Null);
        if code != 200 {
            return Err(v
                .get("error")
                .and_then(|e| e.as_str())
                .map(String::from)
                .unwrap_or_else(|| format!("요청 실패 ({code})")));
        }
        Ok(v)
    }
}

fn unchunk(b: &[u8]) -> Vec<u8> {
    let mut out = Vec::new();
    let mut i = 0;
    while i < b.len() {
        let Some(e) = b[i..].windows(2).position(|w| w == b"\r\n") else {
            break;
        };
        let n =
            usize::from_str_radix(String::from_utf8_lossy(&b[i..i + e]).trim(), 16).unwrap_or(0);
        if n == 0 {
            break;
        }
        let s = i + e + 2;
        out.extend_from_slice(&b[s..(s + n).min(b.len())]);
        i = s + n + 2;
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn url() {
        let a = Api::from_url("http://127.0.0.1:5000/#abc").unwrap();
        assert_eq!(a.host, "127.0.0.1:5000");
        assert_eq!(a.token, "abc");
        assert!(Api::from_url("http://x/").is_none());
        assert_eq!(unchunk(b"3\r\nabc\r\n2\r\nde\r\n0\r\n\r\n"), b"abcde");
    }
}
