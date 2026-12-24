//! Matching a closure's packages against the index.

use std::collections::{HashMap, HashSet};

use serde::{Deserialize, Serialize};

use crate::feed::Advisory;
use crate::index::Index;
use crate::rule::{Rule, normalize};

/// What the agent's /api/packages lists.
#[derive(Debug, Clone, PartialEq, Eq, Hash, Deserialize)]
pub struct Package {
    pub pname: String,
    #[serde(default)]
    pub version: String,
}

#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct Finding {
    pub pname: String,
    pub version: String,
    pub id: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub score: Option<f32>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub severity: Option<String>,
    pub published: String,
    pub summary: String,
}

/// nixpkgs names whose NVD product name differs. Extend as false
/// negatives turn up; false positives go in the ignore list.
const ALIASES: &[(&str, &str)] = &[
    ("linux", "linux-kernel"),
    ("python3", "python"),
    ("nodejs", "node.js"),
    ("openjdk", "jdk"),
    ("gnupg", "gnupg2"),
    ("libjpeg-turbo", "libjpeg-turbo"),
];

/// The product names a nixpkgs pname may go by.
fn names(pname: &str) -> Vec<String> {
    let mut out = vec![normalize(pname)];
    // "python3.13-requests" is the PyPI package "requests"
    if let Some((_, pkg)) = pname
        .strip_prefix("python3")
        .and_then(|rest| rest.split_once('-'))
    {
        out.push(normalize(pkg));
    }
    for &(nix, nvd) in ALIASES {
        if out[0] == nix {
            out.push(nvd.to_string());
        }
    }
    out.dedup();
    out
}

/// Rules by product name, built once per scan.
struct Lookup<'a> {
    by_product: HashMap<&'a str, Vec<(&'a Advisory, &'a Rule)>>,
}

impl<'a> Lookup<'a> {
    fn new(index: &'a Index) -> Self {
        let mut by_product: HashMap<&str, Vec<_>> = HashMap::new();
        for a in index.advisories.values() {
            for r in &a.rules {
                for p in &r.products {
                    by_product.entry(p.as_str()).or_default().push((a, r));
                }
            }
        }
        Lookup { by_product }
    }
}

/// Every (package, CVE) the index says is affected, worst first. Packages
/// without a version can't be matched and are skipped.
pub fn scan(index: &Index, packages: &[Package], ignore: &HashSet<String>) -> Vec<Finding> {
    let lookup = Lookup::new(index);
    let unique: HashSet<&Package> = packages.iter().filter(|p| !p.version.is_empty()).collect();
    let mut out = Vec::new();
    for p in unique {
        let mut seen = HashSet::new();
        for name in names(&p.pname) {
            for (a, rule) in lookup.by_product.get(name.as_str()).into_iter().flatten() {
                if ignore.contains(&a.id) || seen.contains(&a.id) || !rule.affects(&p.version) {
                    continue;
                }
                seen.insert(a.id.clone());
                out.push(Finding {
                    pname: p.pname.clone(),
                    version: p.version.clone(),
                    id: a.id.clone(),
                    score: a.score,
                    severity: a.severity.clone(),
                    published: a.published.clone(),
                    summary: a.summary.clone(),
                });
            }
        }
    }
    out.sort_by(|x, y| {
        let s = |f: &Finding| f.score.unwrap_or(-1.0);
        s(y).total_cmp(&s(x))
            .then_with(|| x.pname.cmp(&y.pname))
            .then_with(|| x.id.cmp(&y.id))
    });
    out
}

/// One CVE id per line; `#` starts a comment.
pub fn parse_ignore(text: &str) -> HashSet<String> {
    text.lines()
        .map(|l| l.split('#').next().unwrap_or("").trim())
        .filter(|l| !l.is_empty())
        .map(String::from)
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::feed::read;

    const FEED: &str = r#"{"vulnerabilities": [
      {"cve": {"id": "CVE-2026-10", "published": "2026-02-01T00:00:00", "vulnStatus": "Analyzed",
        "descriptions": [{"lang": "en", "value": "curl bug"}],
        "metrics": {"cvssMetricV31": [{"type": "Primary", "cvssData": {"baseScore": 7.5, "baseSeverity": "HIGH"}}]},
        "configurations": [{"nodes": [{"cpeMatch": [
          {"vulnerable": true, "criteria": "cpe:2.3:a:haxx:curl:*:*:*:*:*:*:*:*", "versionEndExcluding": "8.11.1"}]}]}]}},
      {"cve": {"id": "CVE-2026-11", "published": "2026-03-01T00:00:00", "vulnStatus": "Received",
        "descriptions": [{"lang": "en", "value": "kernel bug"}],
        "affected": [{"affectedData": [{"product": "Linux", "defaultStatus": "affected", "versions": [
          {"version": "6.18.60", "lessThanOrEqual": "6.18.*", "status": "unaffected"}]}]}]}},
      {"cve": {"id": "CVE-2026-12", "published": "2026-04-01T00:00:00", "vulnStatus": "Received",
        "descriptions": [{"lang": "en", "value": "requests bug"}],
        "affected": [{"affectedData": [{"product": "requests", "packageName": "requests", "versions": [
          {"version": "0", "lessThan": "2.33.0", "status": "affected"}]}]}]}}
    ]}"#;

    fn pkg(pname: &str, version: &str) -> Package {
        Package {
            pname: pname.into(),
            version: version.into(),
        }
    }

    fn ids(f: &[Finding]) -> Vec<(&str, &str)> {
        f.iter()
            .map(|f| (f.pname.as_str(), f.id.as_str()))
            .collect()
    }

    #[test]
    fn finds_and_ignores() {
        let mut index = Index::default();
        index.apply(read(FEED.as_bytes()).unwrap());
        let pkgs = [
            pkg("curl", "8.10.0"),
            pkg("curl", "8.10.0"), // a second output of the same package
            pkg("linux", "6.18.12"),
            pkg("python3.13-requests", "2.32.3"),
            pkg("etc", ""),
            pkg("openssl", "3.4.1"),
        ];
        let found = scan(&index, &pkgs, &HashSet::new());
        assert_eq!(
            ids(&found),
            [
                ("curl", "CVE-2026-10"),
                ("linux", "CVE-2026-11"),
                ("python3.13-requests", "CVE-2026-12")
            ]
        );
        assert_eq!(found[0].score, Some(7.5));

        // fixed versions
        let pkgs = [
            pkg("curl", "8.11.1"),
            pkg("linux", "6.18.68"),
            pkg("python3.13-requests", "2.33.0"),
        ];
        assert!(scan(&index, &pkgs, &HashSet::new()).is_empty());

        let ignore = parse_ignore("# false positive\nCVE-2026-10  # curl on windows only\n\n");
        let found = scan(&index, &[pkg("curl", "8.10.0")], &ignore);
        assert!(found.is_empty());
    }

    #[test]
    fn aliases() {
        assert_eq!(names("linux"), ["linux", "linux-kernel"]);
        assert_eq!(
            names("python3.13-requests"),
            ["python3.13-requests", "requests"]
        );
        assert_eq!(names("curl"), ["curl"]);
    }
}
