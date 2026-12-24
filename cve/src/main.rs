//! fleet-cve: match NixOS closures against the NVD CVE feeds.
//!
//!   fleet-cve update --dir DIR [--full]
//!       Refresh DIR/index.json.gz from the NVD feeds.
//!   fleet-cve scan --dir DIR [--ignore FILE] < packages.json
//!       Read [{"pname", "version"}] and print {"updated", "findings"}.
//!   fleet-cve stats --dir DIR
//!       Advisories and products in the index.

mod feed;
mod index;
mod rule;
mod scan;
mod version;

use std::collections::{HashMap, HashSet};
use std::error::Error;
use std::io;
use std::path::PathBuf;
use std::process::ExitCode;
use std::time::{SystemTime, UNIX_EPOCH};

use flate2::read::GzDecoder;

use index::Index;

type Result<T> = std::result::Result<T, Box<dyn Error>>;

const FEEDS: &str = "https://nvd.nist.gov/feeds/json/cve/2.0";
/// The "modified" feed covers eight days; leave a day of slack.
const INCREMENTAL_MAX: u64 = 7 * 24 * 3600;

struct Args {
    cmd: String,
    dir: PathBuf,
    ignore: Option<PathBuf>,
    full: bool,
}

fn args() -> Result<Args> {
    let mut it = std::env::args().skip(1);
    let cmd = it
        .next()
        .ok_or("usage: fleet-cve update|scan|stats --dir DIR")?;
    let (mut dir, mut ignore, mut full) = (None, None, false);
    while let Some(a) = it.next() {
        match a.as_str() {
            "--dir" => dir = it.next().map(PathBuf::from),
            "--ignore" => ignore = it.next().map(PathBuf::from),
            "--full" => full = true,
            other => return Err(format!("unknown argument {other:?}").into()),
        }
    }
    let dir = dir.ok_or("--dir is required")?;
    Ok(Args {
        cmd,
        dir,
        ignore,
        full,
    })
}

fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0)
}

/// Downloads and reads one feed; `None` if NVD doesn't have it (404).
fn fetch(name: &str) -> Result<Option<Vec<feed::Entry>>> {
    let url = format!("{FEEDS}/nvdcve-2.0-{name}.json.gz");
    eprintln!("fetching {url}");
    // native-tls (OpenSSL): ureq's default, rustls on aws-lc, wants a
    // system AWS-LC under Nix.
    let tls = ureq::tls::TlsConfig::builder()
        .provider(ureq::tls::TlsProvider::NativeTls)
        .build();
    let agent: ureq::Agent = ureq::Agent::config_builder().tls_config(tls).build().into();
    let resp = match agent.get(&url).call() {
        Ok(r) => r,
        Err(ureq::Error::StatusCode(404)) => return Ok(None),
        Err(e) => return Err(format!("{url}: {e}").into()),
    };
    let body = resp.into_body().into_reader();
    let entries = feed::read(GzDecoder::new(body)).map_err(|e| format!("{url}: {e}"))?;
    Ok(Some(entries))
}

fn update(a: &Args) -> Result<()> {
    std::fs::create_dir_all(&a.dir)?;
    let path = a.dir.join("index.json.gz");
    let t = now();
    let mut index = match Index::load(&path)? {
        Some(i)
            if !a.full
                && i.format == feed::FORMAT
                && t.saturating_sub(i.updated) < INCREMENTAL_MAX =>
        {
            i
        }
        // Missing, too old to catch up, or built by an older reading of the
        // feeds: start over.
        _ => {
            let mut i = Index {
                format: feed::FORMAT,
                full: t,
                ..Index::default()
            };
            // A rough year is enough: the year after is tried too, and a
            // feed that doesn't exist yet is a 404.
            let year = 1970 + t / 31_556_952;
            for y in 2002..=year + 1 {
                if let Some(entries) = fetch(&y.to_string())? {
                    i.apply(entries);
                }
            }
            i
        }
    };
    let entries = fetch("modified")?.ok_or("no modified feed")?;
    index.apply(entries);
    index.updated = t;
    index.save(&path)?;
    eprintln!("{} advisories", index.advisories.len());
    Ok(())
}

fn load(a: &Args) -> Result<Index> {
    let path = a.dir.join("index.json.gz");
    Index::load(&path)?.ok_or_else(|| format!("no index at {}; run update", path.display()).into())
}

fn scan(a: &Args) -> Result<()> {
    let ignore = match &a.ignore {
        Some(p) => scan::parse_ignore(&std::fs::read_to_string(p)?),
        None => HashSet::new(),
    };
    let packages: Vec<scan::Package> = serde_json::from_reader(io::stdin().lock())?;
    // Names first, so the index load keeps only what can match.
    let wanted = scan::wanted(&packages);
    let path = a.dir.join("index.json.gz");
    let index = Index::load_filtered(&path, |adv| scan::relevant(adv, &wanted))?
        .ok_or_else(|| format!("no index at {}; run update", path.display()))?;
    let findings = scan::scan(&index, &packages, &ignore);
    let out = serde_json::json!({ "updated": index.updated, "findings": findings });
    serde_json::to_writer(io::stdout().lock(), &out)?;
    Ok(())
}

fn stats(a: &Args) -> Result<()> {
    let index = load(a)?;
    let mut products: HashMap<&str, usize> = HashMap::new();
    for adv in index.advisories.values() {
        for r in &adv.rules {
            for p in &r.products {
                *products.entry(p).or_default() += 1;
            }
        }
    }
    let mut top: Vec<_> = products.iter().collect();
    top.sort_by(|a, b| b.1.cmp(a.1));
    println!(
        "advisories {}, products {}",
        index.advisories.len(),
        products.len()
    );
    for (p, n) in top.iter().take(20) {
        println!("{n:>7} {p}");
    }
    Ok(())
}

fn main() -> ExitCode {
    let run = || -> Result<()> {
        let a = args()?;
        match a.cmd.as_str() {
            "update" => update(&a),
            "scan" => scan(&a),
            "stats" => stats(&a),
            other => Err(format!("unknown command {other:?}").into()),
        }
    };
    match run() {
        Ok(()) => ExitCode::SUCCESS,
        Err(e) => {
            eprintln!("fleet-cve: {e}");
            ExitCode::FAILURE
        }
    }
}
