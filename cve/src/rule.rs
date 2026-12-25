//! Which versions of a product a CVE affects.
//!
//! Both NVD sources (CPE `configurations` and the CNA's `affected` block)
//! are turned into the same shape by `feed.rs`: a `Rule` per product, a
//! default, and ranges that say "these versions are (un)affected".

use serde::{Deserialize, Serialize};

use crate::version;

/// One end of a range.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Bound {
    pub version: String,
    pub inclusive: bool,
}

/// `from..to` (either end open when `None`) with a status. An exact
/// version is `from == to`, both inclusive.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Range {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub from: Option<Bound>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub to: Option<Bound>,
    pub affected: bool,
}

/// What a CVE says about the products named in `products` (normalized,
/// see `normalize`).
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct Rule {
    pub products: Vec<String>,
    /// Status of a version no range mentions (CVE 5 `defaultStatus`).
    #[serde(default)]
    pub default_affected: bool,
    pub ranges: Vec<Range>,
}

impl Range {
    /// Whether `v` falls inside this range, ignoring `affected`.
    ///
    /// TODO(kevin): yours. Use `version::compare`. A `None` end is open.
    /// Inclusive `from` means `v >= from`, exclusive means `v > from`;
    /// likewise for `to`. Both ends must hold. Try writing it as one
    /// expression with `Option::map_or` per end.
    pub fn contains(&self, v: &str) -> bool {
        let above_from = self.from.as_ref().is_none_or(|f| {
            let c = version::compare(v, &f.version);
            c.is_gt() || (c.is_eq() && f.inclusive)
        });
        let below_to = self.to.as_ref().is_none_or(|t| {
            let c = version::compare(v, &t.version);
            c.is_lt() || (c.is_eq() && t.inclusive)
        });
        above_from && below_to
    }
}

impl Rule {
    /// Whether this rule says version `v` is affected.
    ///
    /// TODO(kevin): yours. The semantics (the tests below pin them):
    /// 1. A range with `affected: false` that contains `v` wins: vendors
    ///    list fixed versions as "unaffected" next to a wide "affected"
    ///    range.
    /// 2. Otherwise, any range with `affected: true` containing `v`.
    /// 3. Otherwise `default_affected`.
    ///
    /// `Iterator::any` and `filter` make this short.
    pub fn affects(&self, v: &str) -> bool {
        if self.ranges.iter().any(|r| !r.affected && r.contains(v)) {
            return false;
        }
        self.ranges.iter().any(|r| r.affected && r.contains(v)) || self.default_affected
    }

    /// The oldest release after `v` the rule says is fixed, for a `v` it
    /// affects: the exclusive end of an affected range holding `v`, or the
    /// inclusive start of a later unaffected one (the kernel lists one per
    /// stable branch: 6.18.69, 7.3.10, 7.4). None when nothing is known
    /// to be fixed yet.
    pub fn fixed_after(&self, v: &str) -> Option<&str> {
        let ends = self
            .ranges
            .iter()
            .filter(|r| r.affected && r.contains(v))
            .filter_map(|r| r.to.as_ref().filter(|t| !t.inclusive));
        let starts = self
            .ranges
            .iter()
            .filter(|r| !r.affected)
            .filter_map(|r| r.from.as_ref().filter(|f| f.inclusive));
        ends.chain(starts)
            .map(|b| b.version.as_str())
            .filter(|f| version::compare(f, v).is_gt())
            .min_by(|a, b| version::compare(a, b))
    }
}

/// Product names from NVD ("OATH Toolkit", "linux_kernel") and nixpkgs
/// ("oath-toolkit") meet as lowercase words joined by '-'.
pub fn normalize(name: &str) -> String {
    name.trim()
        .to_lowercase()
        .split([' ', '_', '-'])
        .filter(|w| !w.is_empty())
        .collect::<Vec<_>>()
        .join("-")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn b(v: &str, inclusive: bool) -> Option<Bound> {
        Some(Bound {
            version: v.into(),
            inclusive,
        })
    }

    #[test]
    fn normalizes() {
        assert_eq!(normalize("OATH Toolkit"), "oath-toolkit");
        assert_eq!(normalize("linux_kernel"), "linux-kernel");
        assert_eq!(normalize(" util-linux "), "util-linux");
    }

    #[test]
    fn range_contains() {
        // [2.0.1, 2.6.15)
        let r = Range {
            from: b("2.0.1", true),
            to: b("2.6.15", false),
            affected: true,
        };
        assert!(r.contains("2.0.1"));
        assert!(r.contains("2.6.9"));
        assert!(!r.contains("2.6.15"));
        assert!(!r.contains("2.0"));

        // (1.0, 1.5]
        let r = Range {
            from: b("1.0", false),
            to: b("1.5", true),
            affected: true,
        };
        assert!(!r.contains("1.0"));
        assert!(r.contains("1.5"));

        // exact
        let r = Range {
            from: b("3.4.1", true),
            to: b("3.4.1", true),
            affected: true,
        };
        assert!(r.contains("3.4.1"));
        assert!(!r.contains("3.4.2"));

        // open both ends: every version
        let r = Range {
            from: None,
            to: None,
            affected: true,
        };
        assert!(r.contains("0.0.1"));

        // only an upper end
        let r = Range {
            from: None,
            to: b("8.11.0", false),
            affected: true,
        };
        assert!(r.contains("8.10.1"));
        assert!(!r.contains("8.11.0"));
    }

    #[test]
    fn rule_affects() {
        // Typical CNA shape: affected from 6.0, but 6.1.50 and later fixed.
        let rule = Rule {
            products: vec!["thing".into()],
            default_affected: false,
            ranges: vec![
                Range {
                    from: b("6.0", true),
                    to: None,
                    affected: true,
                },
                Range {
                    from: b("6.1.50", true),
                    to: None,
                    affected: false,
                },
            ],
        };
        assert!(!rule.affects("5.15"));
        assert!(rule.affects("6.1.49"));
        assert!(!rule.affects("6.1.50"));
        assert!(!rule.affects("6.2"));

        // defaultStatus "affected", one fixed version listed.
        let rule = Rule {
            products: vec!["thing".into()],
            default_affected: true,
            ranges: vec![Range {
                from: b("2.0", true),
                to: None,
                affected: false,
            }],
        };
        assert!(rule.affects("1.9"));
        assert!(!rule.affects("2.0"));
    }

    #[test]
    fn rule_fixed_after() {
        // The kernel's shape: affected by default, a fix per stable branch.
        let fixed_from = |v: &str| Range {
            from: b(v, true),
            to: b(&format!("{v}.999"), false),
            affected: false,
        };
        let rule = Rule {
            products: vec!["linux".into()],
            default_affected: true,
            ranges: vec![
                fixed_from("6.18.69"),
                fixed_from("7.3.10"),
                Range {
                    from: b("7.4", true),
                    to: None,
                    affected: false,
                },
            ],
        };
        assert_eq!(rule.fixed_after("6.18.68"), Some("6.18.69"));
        assert_eq!(rule.fixed_after("7.3.2"), Some("7.3.10"));

        // An affected range's exclusive end; an inclusive end says nothing
        // about which release fixed it.
        let rule = |inclusive| Rule {
            products: vec!["curl".into()],
            default_affected: false,
            ranges: vec![Range {
                from: b("7.0", true),
                to: b("8.11.1", inclusive),
                affected: true,
            }],
        };
        assert_eq!(rule(false).fixed_after("8.10.0"), Some("8.11.1"));
        assert_eq!(rule(true).fixed_after("8.10.0"), None);
    }
}
