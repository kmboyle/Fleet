//! Version comparison, the way Nix does it.
//!
//! nixpkgs versions are what we have on one side ("3.0.20", "2.3pre1",
//! "unstable-2024-01-01"), so ranges from the NVD are compared with the
//! same rules as `builtins.compareVersions`. NVD versions are mostly plain
//! dotted numbers, which those rules handle as you'd expect.

use std::cmp::Ordering;

/// Compares two versions like `builtins.compareVersions`.
///
/// TODO(kevin): yours to write. The test table below is the ground truth:
/// every row came from `nix eval` with `builtins.compareVersions`.
///
/// Hints, in the order you'll need them:
/// - Nix splits a version into components. A component is a run of digits
///   or a run of anything that is neither a digit nor a separator; `.` and
///   `-` only separate. So "2.3pre1" is ["2", "3", "pre", "1"] and
///   "1.2-rc1" is ["1", "2", "rc", "1"]. Write that as an iterator (a
///   small struct with `impl Iterator for Components<'_>` over `&str`
///   slices, no allocation) or start with a `Vec<&str>`, then improve.
/// - Walk both component lists together. A missing component counts as "".
/// - Two numbers compare as numbers ("10" > "9"). Parse with
///   `str::parse::<u64>()`, or compare by length then lexically to never
///   overflow.
/// - "" is less than a number, "pre" is less than everything else, a
///   number is greater than a word, and two words compare as strings.
///   That's why "1.2-rc1" > "1.2": "rc" vs "" is word vs nothing. Look at
///   the rows with "pre" and "a"/"c" to check your order.
/// - `Ordering` has `.then_with()`, and the first non-`Equal` component
///   decides.
pub fn compare(a: &str, b: &str) -> Ordering {
    let _ = (a, b);
    todo!("compare versions like builtins.compareVersions")
}

#[cfg(test)]
mod tests {
    use super::*;

    // (a, b, builtins.compareVersions a b)
    const NIX: &[(&str, &str, i8)] = &[
        ("1.0", "2.3", -1),
        ("2.1", "2.3", -1),
        ("2.3", "2.3", 0),
        ("2.5", "2.3", 1),
        ("3.1", "2.3", 1),
        ("2.3.1", "2.3", 1),
        ("2.3.1", "2.3a", 1),
        ("2.3pre1", "2.3", -1),
        ("2.3pre3", "2.3pre12", -1),
        ("2.3a", "2.3c", -1),
        ("2.3pre1", "2.3c", -1),
        ("2.3pre1", "2.3q", -1),
        ("1.10", "1.9", 1),
        ("3.0.20", "3.0.9", 1),
        ("1.2-rc1", "1.2", 1),
        ("2026-01-05", "2025-12-31", 1),
        ("1.0", "1.0.0", -1),
        ("unstable-2024-01-01", "1.0", -1),
        ("1.2.3b", "1.2.3", 1),
        ("0", "0.1", -1),
    ];

    fn ord(n: i8) -> Ordering {
        n.cmp(&0)
    }

    #[test]
    fn matches_nix() {
        for &(a, b, want) in NIX {
            assert_eq!(compare(a, b), ord(want), "compare({a:?}, {b:?})");
            // and the other way round
            assert_eq!(compare(b, a), ord(-want), "compare({b:?}, {a:?})");
        }
    }
}
