//! The advisories we know, kept as gzipped JSON between runs.
//!
//! A full update reads every yearly feed (2002 on, ~300 MB gzipped); after
//! that the nightly update only reads the "modified" feed, which covers
//! the last eight days. Older than that, it starts over.

use std::collections::BTreeMap;
use std::fs::{self, File};
use std::io::{self, BufReader, BufWriter};
use std::path::Path;

use flate2::Compression;
use flate2::read::GzDecoder;
use flate2::write::GzEncoder;
use serde::{Deserialize, Serialize};

use crate::feed::{Advisory, Entry};

#[derive(Debug, Default, Serialize, Deserialize)]
pub struct Index {
    /// Unix seconds of the last full update and of the last update.
    pub full: u64,
    pub updated: u64,
    pub advisories: BTreeMap<String, Advisory>,
}

impl Index {
    /// Adds, replaces or drops each entry's advisory.
    pub fn apply(&mut self, entries: Vec<Entry>) {
        for e in entries {
            match e {
                Entry::Keep(a) => {
                    self.advisories.insert(a.id.clone(), a);
                }
                Entry::Drop(id) => {
                    self.advisories.remove(&id);
                }
            }
        }
    }

    /// `None` when there's no index yet.
    pub fn load(path: &Path) -> io::Result<Option<Index>> {
        let f = match File::open(path) {
            Ok(f) => f,
            Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(None),
            Err(e) => return Err(e),
        };
        let index = serde_json::from_reader(BufReader::new(GzDecoder::new(f)))?;
        Ok(Some(index))
    }

    /// Writes next to `path` and renames, so a reader never sees half.
    pub fn save(&self, path: &Path) -> io::Result<()> {
        let tmp = path.with_extension("tmp");
        {
            // Buffer above the encoder: serde makes many tiny writes, and
            // each one would be its own deflate call.
            let mut w = BufWriter::with_capacity(
                1 << 20,
                GzEncoder::new(File::create(&tmp)?, Compression::default()),
            );
            serde_json::to_writer(&mut w, self)?;
            w.into_inner()
                .map_err(|e| e.into_error())?
                .finish()?
                .sync_all()?;
        }
        fs::rename(tmp, path)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn adv(id: &str) -> Advisory {
        Advisory {
            id: id.into(),
            published: "2026-01-01".into(),
            score: None,
            severity: None,
            summary: String::new(),
            rules: vec![],
        }
    }

    #[test]
    fn applies_and_round_trips() {
        let mut i = Index::default();
        i.apply(vec![Entry::Keep(adv("CVE-1")), Entry::Keep(adv("CVE-2"))]);
        i.apply(vec![Entry::Drop("CVE-1".into())]);
        assert_eq!(i.advisories.keys().collect::<Vec<_>>(), ["CVE-2"]);

        let dir = std::env::temp_dir().join(format!("fleet-cve-test-{}", std::process::id()));
        fs::create_dir_all(&dir).unwrap();
        let path = dir.join("index.json.gz");
        i.updated = 42;
        i.save(&path).unwrap();
        let back = Index::load(&path).unwrap().unwrap();
        assert_eq!(back.updated, 42);
        assert_eq!(back.advisories, i.advisories);
        assert!(Index::load(&dir.join("missing")).unwrap().is_none());
        fs::remove_dir_all(dir).unwrap();
    }
}
