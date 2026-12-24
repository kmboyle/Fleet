//! The NVD CVE 2.0 JSON feeds (nvdcve-2.0-<year>.json.gz), read into
//! `Advisory`s.
//!
//! Two sources say which versions are affected:
//! - `configurations`: NVD's own CPE match criteria. Only analyzed CVEs
//!   have them, and NVD is far behind (69 of 5915 in a December 2026
//!   "recent" feed).
//! - `affected`: the CNA's CVE 5 data (vendor, product, version ranges
//!   with a status). Almost every CVE has it.
//!
//! Both become `Rule`s. A year's feed is hundreds of MB of JSON, so it is
//! read item by item: only the small `Advisory`s stay in memory.

use std::fmt;
use std::io::Read;

use serde::de::{self, Deserializer, SeqAccess, Visitor};
use serde::{Deserialize, Serialize};

use crate::rule::{Bound, Range, Rule, normalize};

/// What the index keeps of a CVE.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Advisory {
    pub id: String,
    /// YYYY-MM-DD
    pub published: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub score: Option<f32>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub severity: Option<String>,
    pub summary: String,
    pub rules: Vec<Rule>,
}

/// One feed item: an advisory to store, or an id to drop (rejected, or
/// nothing we can match on).
pub enum Entry {
    Keep(Advisory),
    Drop(String),
}

/// Reads a whole (decompressed) feed.
pub fn read(r: impl Read) -> serde_json::Result<Vec<Entry>> {
    let feed: Feed = serde_json::from_reader(std::io::BufReader::new(r))?;
    Ok(feed.vulnerabilities)
}

#[derive(Deserialize)]
struct Feed {
    #[serde(deserialize_with = "entries")]
    vulnerabilities: Vec<Entry>,
}

/// Visits the `vulnerabilities` array, converting each item as it goes.
fn entries<'de, D: Deserializer<'de>>(d: D) -> Result<Vec<Entry>, D::Error> {
    struct V;
    impl<'de> Visitor<'de> for V {
        type Value = Vec<Entry>;
        fn expecting(&self, f: &mut fmt::Formatter) -> fmt::Result {
            f.write_str("an array of vulnerabilities")
        }
        fn visit_seq<A: SeqAccess<'de>>(self, mut seq: A) -> Result<Self::Value, A::Error> {
            let mut out = Vec::new();
            while let Some(item) = seq.next_element::<Item>()? {
                out.push(convert(item.cve));
            }
            Ok(out)
        }
    }
    d.deserialize_seq(V).map_err(de::Error::custom)
}

#[derive(Deserialize)]
struct Item {
    cve: Cve,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Cve {
    id: String,
    #[serde(default)]
    published: String,
    #[serde(default)]
    vuln_status: String,
    #[serde(default)]
    descriptions: Vec<Description>,
    #[serde(default)]
    metrics: Metrics,
    #[serde(default)]
    configurations: Vec<Configuration>,
    #[serde(default)]
    affected: Vec<Affected>,
}

#[derive(Deserialize)]
struct Description {
    lang: String,
    value: String,
}

#[derive(Default, Deserialize)]
struct Metrics {
    #[serde(default, rename = "cvssMetricV31")]
    v31: Vec<Metric>,
    #[serde(default, rename = "cvssMetricV30")]
    v30: Vec<Metric>,
    #[serde(default, rename = "cvssMetricV40")]
    v40: Vec<Metric>,
    #[serde(default, rename = "cvssMetricV2")]
    v2: Vec<Metric>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Metric {
    #[serde(default, rename = "type")]
    kind: String,
    cvss_data: CvssData,
    /// v2 keeps the severity here, not in cvssData.
    #[serde(default)]
    base_severity: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct CvssData {
    base_score: f32,
    #[serde(default)]
    base_severity: Option<String>,
}

#[derive(Deserialize)]
struct Configuration {
    #[serde(default)]
    nodes: Vec<Node>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Node {
    #[serde(default)]
    cpe_match: Vec<CpeMatch>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct CpeMatch {
    vulnerable: bool,
    criteria: String,
    version_start_including: Option<String>,
    version_start_excluding: Option<String>,
    version_end_including: Option<String>,
    version_end_excluding: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Affected {
    #[serde(default)]
    affected_data: Vec<AffectedData>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct AffectedData {
    #[serde(default)]
    product: String,
    #[serde(default)]
    package_name: Option<String>,
    #[serde(default)]
    cpes: Vec<String>,
    #[serde(default, rename = "collectionURL")]
    collection_url: Option<String>,
    #[serde(default)]
    default_status: Option<String>,
    #[serde(default)]
    versions: Vec<AffectedVersion>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct AffectedVersion {
    #[serde(default)]
    version: String,
    #[serde(default)]
    status: String,
    #[serde(default)]
    version_type: Option<String>,
    less_than: Option<String>,
    less_than_or_equal: Option<String>,
}

const SUMMARY_MAX: usize = 280;

/// Bump when the reading of the feeds changes, so `update` rebuilds an
/// index made the old way instead of only applying the latest changes.
/// 1: CPE rules win over the CNA's; commit and RPM-epoch versions skipped;
/// "before X-rc1" is "before X"; no default "affected" without exceptions.
pub const FORMAT: u32 = 1;

fn convert(c: Cve) -> Entry {
    if c.vuln_status == "Rejected" {
        return Entry::Drop(c.id);
    }
    let mut rules: Vec<Rule> = cpe_rules(&c.configurations)
        .into_iter()
        .filter_map(sharpen)
        .collect();
    // NVD's analysts write the CPE ranges after reading the CNA's, and fix
    // what the CNA left open or odd ("2.7 and later", "before 5.42.3-RC1",
    // "before <commit>"). Where both name a product, the CPE rule wins.
    let cna: Vec<Rule> = c
        .affected
        .iter()
        .flat_map(|a| &a.affected_data)
        .filter_map(affected_rule)
        .filter_map(sharpen)
        .filter(|r| {
            !r.products
                .iter()
                .any(|p| rules.iter().any(|c| c.products.contains(p)))
        })
        .collect();
    rules.extend(cna);
    if rules.is_empty() {
        return Entry::Drop(c.id);
    }
    let (score, severity) = score(&c.metrics);
    let summary = c
        .descriptions
        .iter()
        .find(|d| d.lang == "en")
        .map(|d| shorten(d.value.trim(), SUMMARY_MAX))
        .unwrap_or_default();
    Entry::Keep(Advisory {
        id: c.id,
        published: c.published.chars().take(10).collect(),
        score,
        severity,
        summary,
        rules,
    })
}

/// Drops what says "every version": an affected range open at both ends
/// ("cpe:…:firefox:*" with no start or end, a CNA's version "*"), and a
/// rule left with nothing but its default. Old CVEs are full of those, and
/// they'd match today's packages forever (CVE-2007-2176 matched Firefox
/// 162). None when nothing bounded is left.
fn sharpen(mut rule: Rule) -> Option<Rule> {
    rule.ranges
        .retain(|r| !(r.affected && r.from.is_none() && r.to.is_none()));
    let bounded = |r: &Range| r.from.is_some() || r.to.is_some();
    // "Affected by default" with only affected ranges listed ("< 2.4.0")
    // would make the fixed release affected too; the default means
    // something only next to unaffected exceptions (the kernel's shape).
    if rule.default_affected && rule.ranges.iter().all(|r| r.affected) {
        rule.default_affected = false;
    }
    let affected = rule.ranges.iter().any(|r| r.affected);
    let default_with_exceptions =
        rule.default_affected && rule.ranges.iter().any(|r| !r.affected && bounded(r));
    (affected || default_with_exceptions).then_some(rule)
}

/// The first primary score of the newest CVSS version, else any.
fn score(m: &Metrics) -> (Option<f32>, Option<String>) {
    for list in [&m.v31, &m.v30, &m.v40, &m.v2] {
        if let Some(x) = list.iter().find(|x| x.kind == "Primary").or(list.first()) {
            let sev = x
                .cvss_data
                .base_severity
                .clone()
                .or(x.base_severity.clone());
            return (Some(x.cvss_data.base_score), sev.map(|s| s.to_lowercase()));
        }
    }
    (None, None)
}

fn shorten(s: &str, max: usize) -> String {
    let s = s.split_whitespace().collect::<Vec<_>>().join(" ");
    match s.char_indices().nth(max) {
        Some((i, _)) => format!("{}…", &s[..i]),
        None => s,
    }
}

/// A CPE 2.3 name split into its fields, with `\` escapes removed:
/// cpe:2.3:<part>:<vendor>:<product>:<version>:<update>:...
fn cpe_fields(cpe: &str) -> Vec<String> {
    let mut fields = vec![String::new()];
    let mut chars = cpe.chars();
    while let Some(c) = chars.next() {
        match c {
            '\\' => fields.last_mut().unwrap().extend(chars.next()),
            ':' => fields.push(String::new()),
            c => fields.last_mut().unwrap().push(c),
        }
    }
    fields
}

/// Applications and operating systems (the Linux kernel is "o"), not
/// hardware.
fn cpe_product(cpe: &str) -> Option<String> {
    let f = cpe_fields(cpe);
    match f.get(2).map(String::as_str) {
        Some("a" | "o") => f.get(4).map(|p| normalize(p)).filter(|p| !p.is_empty()),
        _ => None,
    }
}

fn bound(v: &Option<String>, inclusive: bool) -> Option<Bound> {
    v.as_ref().map(|v| Bound {
        version: v.clone(),
        inclusive,
    })
}

/// One rule per product from NVD's match criteria. `vulnerable: false`
/// matches are the platform a CVE needs ("running on Linux"), not what it
/// affects, so they're skipped.
fn cpe_rules(configs: &[Configuration]) -> Vec<Rule> {
    let mut rules: Vec<Rule> = Vec::new();
    for m in configs
        .iter()
        .flat_map(|c| &c.nodes)
        .flat_map(|n| &n.cpe_match)
    {
        if !m.vulnerable {
            continue;
        }
        let Some(product) = cpe_product(&m.criteria) else {
            continue;
        };
        let f = cpe_fields(&m.criteria);
        // target_sw "python": a PyPI package (see scan::names)
        let products = match f.get(10).map(String::as_str) {
            Some("python") => vec![format!("pypi:{product}")],
            _ => vec![product],
        };
        let version = f.get(5).map(String::as_str).unwrap_or("*");
        let update = f.get(6).map(String::as_str).unwrap_or("*");
        let range = match version {
            // "-" is "not applicable": nothing to compare against
            "-" | "" => continue,
            "*" => Range {
                from: bound(&m.version_start_including, true)
                    .or(bound(&m.version_start_excluding, false)),
                to: bound(&m.version_end_including, true)
                    .or(bound(&m.version_end_excluding, false)),
                affected: true,
            },
            v => {
                let v = match update {
                    "*" | "-" | "" => v.to_string(),
                    u => format!("{v}-{u}"),
                };
                let b = Some(Bound {
                    version: v,
                    inclusive: true,
                });
                Range {
                    from: b.clone(),
                    to: b,
                    affected: true,
                }
            }
        };
        match rules.iter_mut().find(|r| r.products == products) {
            Some(r) => r.ranges.push(range),
            None => rules.push(Rule {
                products,
                default_affected: false,
                ranges: vec![range],
            }),
        }
    }
    rules
}

/// Versions like "0", "*", "n/a" as a lower end mean "from the start".
fn open_start(v: &str) -> bool {
    matches!(v, "" | "0" | "*" | "n/a" | "unspecified")
}

/// "6.1.*" as an end means "every 6.1": below 6.2. None for other
/// wildcards.
fn below_wildcard(end: &str) -> Option<String> {
    let prefix = end.strip_suffix(".*")?;
    let (head, last) = match prefix.rsplit_once('.') {
        Some((h, l)) => (Some(h), l),
        None => (None, prefix),
    };
    let next = last.parse::<u64>().ok()? + 1;
    Some(match head {
        Some(h) => format!("{h}.{next}"),
        None => next.to_string(),
    })
}

/// A git commit id, short or full: 7+ hex digits with a letter among them.
fn commit_like(v: &str) -> bool {
    v.len() >= 7
        && v.chars().all(|c| c.is_ascii_hexdigit())
        && v.chars().any(|c| c.is_ascii_alphabetic())
}

/// An RPM version with an epoch, "0:2.4.0-1.el10_2": a distro's build
/// (Red Hat lists its own next to upstream's), not comparable to upstream
/// versions.
fn rpm_epoch(v: &str) -> bool {
    v.split_once(':')
        .is_some_and(|(e, _)| !e.is_empty() && e.chars().all(|c| c.is_ascii_digit()))
}

/// "5.42.3-RC1" as an exclusive end means "before 5.42.3": nixpkgs ships
/// releases, and by `compareVersions` 5.42.3 < 5.42.3-RC1, so the fixed
/// release itself would count as affected.
fn before_prerelease(end: &str) -> &str {
    let Some((head, tail)) = end.rsplit_once(['-', '~']) else {
        return end;
    };
    let tag = tail.trim_end_matches(|c: char| c.is_ascii_digit() || c == '.');
    let pre = ["rc", "alpha", "beta", "pre", "a", "b"];
    if pre.iter().any(|p| tag.eq_ignore_ascii_case(p)) {
        head
    } else {
        end
    }
}

/// The CNA's view of one product. Skips git-commit ranges (the kernel CNA
/// lists both commits and releases; the releases are kept) and wildcards
/// other than "*" and "x.y.*".
fn affected_rule(a: &AffectedData) -> Option<Rule> {
    let mut products: Vec<String> = std::iter::once(a.product.as_str())
        .chain(a.package_name.as_deref())
        .map(normalize)
        .chain(a.cpes.iter().filter_map(|c| cpe_product(c)))
        .filter(|p| !p.is_empty() && p != "n/a")
        .collect();
    // A PyPI package (see scan::names): its package name, tagged.
    if a.collection_url
        .as_deref()
        .is_some_and(|u| u.contains("pypi."))
    {
        let name = a.package_name.as_deref().unwrap_or(&a.product);
        products.push(format!("pypi:{}", normalize(name)));
    }
    products.sort();
    products.dedup();
    if products.is_empty() {
        return None;
    }

    let mut ranges = Vec::new();
    for v in &a.versions {
        let affected = match v.status.as_str() {
            "affected" => true,
            "unaffected" => false,
            _ => continue,
        };
        // Commits outside versionType "git" too ("before 9cc451b…"), and
        // distro builds.
        if v.version_type.as_deref() == Some("git")
            || [
                Some(&v.version),
                v.less_than.as_ref(),
                v.less_than_or_equal.as_ref(),
            ]
            .into_iter()
            .flatten()
            .any(|s| commit_like(s) || rpm_epoch(s))
        {
            continue;
        }
        let range = match (&v.less_than, &v.less_than_or_equal) {
            (Some(end), _) | (None, Some(end)) => {
                let to = match end.as_str() {
                    "*" => None,
                    e if e.contains('*') => match below_wildcard(e) {
                        Some(e) => Some(Bound {
                            version: e,
                            inclusive: false,
                        }),
                        None => continue,
                    },
                    e => Some(match &v.less_than {
                        Some(_) => Bound {
                            version: before_prerelease(e).into(),
                            inclusive: false,
                        },
                        None => Bound {
                            version: e.into(),
                            inclusive: true,
                        },
                    }),
                };
                Range {
                    from: (!open_start(&v.version)).then(|| Bound {
                        version: v.version.clone(),
                        inclusive: true,
                    }),
                    to,
                    affected,
                }
            }
            (None, None) => match v.version.as_str() {
                "*" => Range {
                    from: None,
                    to: None,
                    affected,
                },
                x if x.contains('*') || open_start(x) => continue,
                x => {
                    let b = Some(Bound {
                        version: x.into(),
                        inclusive: true,
                    });
                    Range {
                        from: b.clone(),
                        to: b,
                        affected,
                    }
                }
            },
        };
        ranges.push(range);
    }

    let default_affected = a.default_status.as_deref() == Some("affected");
    if ranges.is_empty() && !default_affected {
        return None;
    }
    Some(Rule {
        products,
        default_affected,
        ranges,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    const FEED: &str = r#"{
      "format": "NVD_CVE", "version": "2.0",
      "vulnerabilities": [
        {"cve": {
          "id": "CVE-2026-1", "published": "2026-12-16T17:17:53.093",
          "vulnStatus": "Analyzed",
          "descriptions": [{"lang": "es", "value": "no"}, {"lang": "en", "value": "Heap  overflow\r\nin thing."}],
          "metrics": {"cvssMetricV31": [
            {"source": "x", "type": "Secondary", "cvssData": {"baseScore": 5.0, "baseSeverity": "MEDIUM"}},
            {"source": "nvd", "type": "Primary", "cvssData": {"baseScore": 9.8, "baseSeverity": "CRITICAL"}}
          ]},
          "configurations": [{"nodes": [{"operator": "OR", "negate": false, "cpeMatch": [
            {"vulnerable": true, "criteria": "cpe:2.3:a:haxx:curl:*:*:*:*:*:*:*:*", "versionStartIncluding": "7.0", "versionEndExcluding": "8.11.1", "matchCriteriaId": "a"},
            {"vulnerable": true, "criteria": "cpe:2.3:a:haxx:curl:8.12.0:rc1:*:*:*:*:*:*", "matchCriteriaId": "b"},
            {"vulnerable": false, "criteria": "cpe:2.3:o:linux:linux_kernel:-:*:*:*:*:*:*:*", "matchCriteriaId": "c"},
            {"vulnerable": true, "criteria": "cpe:2.3:h:acme:router:1.0:*:*:*:*:*:*:*", "matchCriteriaId": "d"}
          ]}]}],
          "affected": [{"source": "cna", "affectedData": [
            {"vendor": "OATH Toolkit", "product": "OATH Toolkit", "defaultStatus": "unaffected",
             "versions": [{"version": "2.0.1", "lessThan": "2.6.15", "versionType": "semver", "status": "affected"}]},
            {"vendor": "Linux", "product": "Linux", "defaultStatus": "affected",
             "versions": [
               {"version": "1da177e4c3f4", "lessThan": "deadbeef", "versionType": "git", "status": "affected"},
               {"version": "0", "lessThan": "6.0", "versionType": "semver", "status": "unaffected"},
               {"version": "6.1.50", "lessThanOrEqual": "6.1.*", "versionType": "semver", "status": "unaffected"},
               {"version": "6.12", "status": "unaffected"}
             ]},
            {"vendor": "curl", "product": "curl", "defaultStatus": "unaffected",
             "versions": [{"version": "7.0", "lessThan": "*", "versionType": "semver", "status": "affected"}]},
            {"vendor": "perl", "product": "perl", "defaultStatus": "unaffected",
             "versions": [
               {"version": "5.41.0", "lessThan": "5.42.3-RC1", "versionType": "custom", "status": "affected"},
               {"version": "0.11.0", "lessThan": "9cc451b91b74", "versionType": "custom", "status": "affected"}
             ]}
          ]}]
        }},
        {"cve": {"id": "CVE-2026-2", "vulnStatus": "Rejected", "published": "2026-01-01T00:00:00"}},
        {"cve": {"id": "CVE-2026-3", "vulnStatus": "Received", "published": "2026-01-01T00:00:00",
                 "descriptions": [{"lang": "en", "value": "nothing to match"}]}}
      ]
    }"#;

    fn b(v: &str, inclusive: bool) -> Option<Bound> {
        Some(Bound {
            version: v.into(),
            inclusive,
        })
    }

    #[test]
    fn reads_a_feed() {
        let entries = read(FEED.as_bytes()).unwrap();
        assert_eq!(entries.len(), 3);
        assert!(matches!(&entries[1], Entry::Drop(id) if id == "CVE-2026-2"));
        assert!(matches!(&entries[2], Entry::Drop(id) if id == "CVE-2026-3"));

        let Entry::Keep(a) = &entries[0] else {
            panic!("kept")
        };
        assert_eq!(a.id, "CVE-2026-1");
        assert_eq!(a.published, "2026-12-16");
        assert_eq!(a.score, Some(9.8));
        assert_eq!(a.severity.as_deref(), Some("critical"));
        assert_eq!(a.summary, "Heap overflow in thing.");

        assert_eq!(
            a.rules,
            vec![
                Rule {
                    products: vec!["curl".into()],
                    default_affected: false,
                    ranges: vec![
                        Range {
                            from: b("7.0", true),
                            to: b("8.11.1", false),
                            affected: true
                        },
                        Range {
                            from: b("8.12.0-rc1", true),
                            to: b("8.12.0-rc1", true),
                            affected: true
                        },
                    ],
                },
                Rule {
                    products: vec!["oath-toolkit".into()],
                    default_affected: false,
                    ranges: vec![Range {
                        from: b("2.0.1", true),
                        to: b("2.6.15", false),
                        affected: true
                    }],
                },
                Rule {
                    products: vec!["linux".into()],
                    default_affected: true,
                    ranges: vec![
                        Range {
                            from: None,
                            to: b("6.0", false),
                            affected: false
                        },
                        Range {
                            from: b("6.1.50", true),
                            to: b("6.2", false),
                            affected: false
                        },
                        Range {
                            from: b("6.12", true),
                            to: b("6.12", true),
                            affected: false
                        },
                    ],
                },
                // the CNA's "curl 7.0 and later" is gone: NVD's CPE rule
                // names curl too. The commit range is skipped, and
                // "before 5.42.3-RC1" is "before 5.42.3".
                Rule {
                    products: vec!["perl".into()],
                    default_affected: false,
                    ranges: vec![Range {
                        from: b("5.41.0", true),
                        to: b("5.42.3", false),
                        affected: true
                    }],
                },
            ]
        );
    }

    #[test]
    fn drops_every_version() {
        let open = |affected| Range {
            from: None,
            to: None,
            affected,
        };
        let fixed = Range {
            from: b("2.0", true),
            to: None,
            affected: false,
        };
        let rule = |default_affected, ranges| Rule {
            products: vec!["x".into()],
            default_affected,
            ranges,
        };

        // "cpe:…:firefox:*" alone, or default "affected" and nothing else
        assert_eq!(sharpen(rule(false, vec![open(true)])), None);
        assert_eq!(sharpen(rule(true, vec![])), None);
        assert_eq!(sharpen(rule(true, vec![open(false)])), None);
        // an open range next to a bounded one: only the open one goes
        let exact = Range {
            from: b("1.5", true),
            to: b("1.5", true),
            affected: true,
        };
        assert_eq!(
            sharpen(rule(false, vec![open(true), exact.clone()])),
            Some(rule(false, vec![exact]))
        );
        // the kernel's shape: affected by default, fixed versions listed
        assert!(sharpen(rule(true, vec![fixed])).is_some());
        // affected by default, only affected versions listed: the default
        // goes ("acl < 2.4.0" mustn't match 2.4.0)
        let below = Range {
            from: None,
            to: b("2.4.0", false),
            affected: true,
        };
        assert_eq!(
            sharpen(rule(true, vec![below.clone()])),
            Some(rule(false, vec![below]))
        );
    }

    #[test]
    fn commits_and_prereleases() {
        assert!(commit_like("9cc451b91b74ba470fd72bd48c121e9f33d24c99"));
        assert!(commit_like("deadbee"));
        assert!(!commit_like("20230101"));
        assert!(!commit_like("1.2.3"));
        assert!(!commit_like("cafe"));

        assert!(rpm_epoch("0:2.4.0-1.el10_2"));
        assert!(!rpm_epoch("2.4.0"));
        assert!(!rpm_epoch(":x"));

        assert_eq!(before_prerelease("5.42.3-RC1"), "5.42.3");
        assert_eq!(before_prerelease("2.0-beta.2"), "2.0");
        assert_eq!(before_prerelease("1.4~rc2"), "1.4");
        assert_eq!(before_prerelease("2.44-79"), "2.44-79");
        assert_eq!(before_prerelease("1.0-ubuntu1"), "1.0-ubuntu1");
        assert_eq!(before_prerelease("3.0"), "3.0");
    }

    #[test]
    fn wildcards() {
        assert_eq!(below_wildcard("6.1.*").as_deref(), Some("6.2"));
        assert_eq!(below_wildcard("5.*").as_deref(), Some("6"));
        assert_eq!(below_wildcard("6.x*"), None);
    }

    #[test]
    fn cpe_escapes() {
        assert_eq!(cpe_fields(r"cpe:2.3:a:x:foo\:bar:1.0")[4], "foo:bar");
        assert_eq!(
            cpe_product("cpe:2.3:o:linux:linux_kernel:*"),
            Some("linux-kernel".into())
        );
        assert_eq!(cpe_product("cpe:2.3:h:acme:router:1.0"), None);
    }

    #[test]
    fn shortens_on_char_boundaries() {
        assert_eq!(shorten("añb", 2), "añ…");
        assert_eq!(shorten("ab", 2), "ab");
    }
}
