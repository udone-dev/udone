//! The official Solid compiler behind a stdin/stdout CLI.
//!
//!   udone-solid once <filename>   source on stdin, JavaScript on stdout
//!   udone-solid serve             many files over one process
//!   udone-solid resolve           npm dependency resolution (see resolve.rs)
//!
//! serve framing: request  "<filename>\t<len>[\tproduction]\n<source>"
//!                response "<ok|err>\t<len>\n<body>"
//!
//! A request is compiled for development unless it says production: then the
//! output has no dev checks and no hot module code.

mod resolve;

use std::io::{self, BufRead, Read, Write};

use solidjs_compiler::{CompileOptions, TransformRefreshOptions, compile, transform_refresh};

fn transform(filename: &str, source: &str, production: bool) -> Result<String, String> {
    let options = CompileOptions {
        filename: Some(filename.into()),
        dev: !production,
        lower_show: production, // dev builds keep <Show> and its stale-read error
        ..CompileOptions::default()
    };
    let jsx = compile(source, &options).map_err(|e| e.to_string())?;
    if production {
        return Ok(jsx.code);
    }
    let refreshed = transform_refresh(
        jsx.code,
        Some(TransformRefreshOptions {
            filename: Some(filename.into()),
            bundler: Some("vite".into()), // emits import.meta.hot
            import_source: Some("solid-js/refresh".into()),
            ..Default::default()
        }),
    )
    .map_err(|e| e.to_string())?;
    Ok(refreshed.code)
}

/// Splits `<filename>\t<len>[\tproduction]`.
fn parse_header(header: &str) -> Option<(&str, usize, bool)> {
    let mut fields = header.split('\t');
    let filename = fields.next()?;
    let len = fields.next()?.parse().ok()?;
    let production = match fields.next() {
        None => false,
        Some("production") => true,
        Some(_) => return None,
    };
    fields
        .next()
        .is_none()
        .then_some((filename, len, production))
}

fn main() -> io::Result<()> {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let args: Vec<&str> = args.iter().map(String::as_str).collect();
    let mut input = io::stdin().lock();
    let mut output = io::stdout().lock();

    match args.as_slice() {
        ["resolve"] => {
            let mut request = String::new();
            input.read_to_string(&mut request)?;
            let response = resolve::resolve(&request).map_err(io::Error::other)?;
            output.write_all(response.as_bytes())?;
        }
        ["serve"] => {
            let mut header = String::new();
            while input.read_line(&mut header)? > 0 {
                let (filename, len, production) = parse_header(header.trim_end())
                    .ok_or_else(|| io::Error::other("bad request header"))?;
                let mut source = vec![0; len];
                input.read_exact(&mut source)?;
                let (status, body) = match String::from_utf8(source) {
                    Ok(source) => match transform(filename, &source, production) {
                        Ok(code) => ("ok", code),
                        Err(message) => ("err", message),
                    },
                    Err(e) => ("err", format!("invalid UTF-8: {e}")),
                };
                write!(output, "{status}\t{}\n{body}", body.len())?;
                output.flush()?;
                header.clear();
            }
        }
        _ => {
            eprintln!("usage: udone-solid serve | resolve");
            std::process::exit(2);
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::parse_header;

    #[test]
    fn parse_header_reads_the_mode() {
        assert_eq!(parse_header("A.tsx\t12"), Some(("A.tsx", 12, false)));
        assert_eq!(
            parse_header("A.tsx\t12\tproduction"),
            Some(("A.tsx", 12, true))
        );
    }

    #[test]
    fn parse_header_rejects_the_rest() {
        for header in [
            "",
            "A.tsx",
            "A.tsx\tx",
            "A.tsx\t12\tdev",
            "A.tsx\t12\tproduction\tx",
        ] {
            assert_eq!(parse_header(header), None, "{header:?}");
        }
    }
}
