//! Dependency resolution and the lockfile, without any I/O here.
//!
//! stdin:  {"reqs": [..], "packuments": {name: packument},
//!          "lock": "<js.lock content>" | null, "frozen": bool,
//!          "publishedBefore": "<RFC 3339>" | null,
//!          "registries": {scope: registry URL}}
//! stdout: {"missing": [name]}                        fetch these and call again
//!         {"packages": [..], "lock": "<content>"}    done

use std::cell::RefCell;
use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::sync::Arc;

use chrono::{DateTime, Utc};
use deno_lockfile::{
    Lockfile, LockfileContent, NpmPackageDependencyLockfileInfo, NpmPackageLockfileInfo,
};
use deno_npm::registry::{NpmPackageInfo, NpmRegistryApi, NpmRegistryPackageInfoLoadError};
use deno_npm::resolution::{
    AddPkgReqsOptions, DefaultTarballUrlProvider, NewestDependencyDateOptions,
    NpmRegistryDefaultTarballUrlProvider, NpmResolutionSnapshot, NpmVersionResolver,
    SnapshotFromLockfileParams, snapshot_from_lockfile,
};
use deno_npm::{NpmPackageId, NpmResolutionPackage};
use deno_semver::VersionReq;
use deno_semver::jsr::JsrDepPackageReq;
use deno_semver::package::{PackageNv, PackageReq};
use serde::Deserialize;
use serde_json::{Value, json};
use url::Url;

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Request {
    reqs: Vec<String>,
    packuments: BTreeMap<String, Arc<NpmPackageInfo>>,
    lock: Option<String>,
    /// The lock must already match `reqs`; nothing is resolved.
    #[serde(default)]
    frozen: bool,
    published_before: Option<DateTime<Utc>>,
    /// The registry of each scope that is not on the npm registry, such as
    /// "@jsr": "https://npm.jsr.io/".
    #[serde(default)]
    registries: Registries,
}

/// Registries by scope. A package of one of them is not on the npm registry,
/// so js.lock records where its tarball is, and takes only a tarball of that
/// registry back.
#[derive(Deserialize, Default)]
struct Registries(BTreeMap<String, String>);

impl Registries {
    /// The registry of a package of that name, or None for the npm registry.
    fn of(&self, name: &str) -> Option<&str> {
        let (scope, _) = name.split_once('/')?;
        self.0.get(scope).map(String::as_str)
    }
}

impl DefaultTarballUrlProvider for Registries {
    fn default_tarball_url(&self, nv: &PackageNv) -> String {
        NpmRegistryDefaultTarballUrlProvider.default_tarball_url(nv)
    }

    /// Not enough on its own: deno_npm takes a tarball of the npm registry
    /// whatever this says, so load_lock checks each package of another
    /// registry again.
    fn is_tarball_url_allowed(&self, nv: &PackageNv, url: &Url) -> bool {
        self.of(&nv.name)
            .and_then(|registry| Url::parse(registry).ok())
            .is_some_and(|registry| registry.origin() == url.origin())
    }
}

struct Registry {
    packuments: BTreeMap<String, Arc<NpmPackageInfo>>,
    missing: RefCell<BTreeSet<String>>,
}

#[async_trait::async_trait(?Send)]
impl NpmRegistryApi for Registry {
    async fn package_info(
        &self,
        name: &str,
    ) -> Result<Arc<NpmPackageInfo>, NpmRegistryPackageInfoLoadError> {
        self.packuments.get(name).cloned().ok_or_else(|| {
            self.missing.borrow_mut().insert(name.to_string());
            NpmRegistryPackageInfoLoadError::PackageNotExists {
                package_name: name.to_string(),
            }
        })
    }
}

/// Loads the locked graph, keeping only the entries package.json still asks for.
/// With `frozen`, any difference between the two is an error instead.
fn load_lock(
    content: &str,
    reqs: &[PackageReq],
    frozen: bool,
    registries: &Registries,
) -> Result<NpmResolutionSnapshot, String> {
    let value: Value = serde_json::from_str(content).map_err(|e| format!("js.lock: {e}"))?;
    if value["version"] != "5" {
        return Err(format!("js.lock: unsupported version {}", value["version"]));
    }
    let mut content = LockfileContent::from_json(value).map_err(|e| format!("js.lock: {e}"))?;
    if frozen {
        let kind_name = |k: deno_semver::package::PackageKind| match k {
            deno_semver::package::PackageKind::Npm => "npm",
            deno_semver::package::PackageKind::Jsr => "jsr",
        };
        let locked: BTreeSet<String> = content
            .packages
            .specifiers
            .keys()
            .map(|k| format!("{}:{}", kind_name(k.kind), k.req))
            .collect();
        let wanted: BTreeSet<String> = reqs.iter().map(|r| format!("npm:{r}")).collect();
        if locked != wanted {
            let added: Vec<_> = wanted.difference(&locked).collect();
            let removed: Vec<_> = locked.difference(&wanted).collect();
            return Err(format!(
                "js.lock does not match package.json (not locked: {added:?}, no longer declared: {removed:?}); run udone tidy"
            ));
        }
    }
    content
        .packages
        .specifiers
        .retain(|k, _| k.kind == deno_semver::package::PackageKind::Npm && reqs.contains(&k.req));
    let lockfile = Lockfile {
        overwrite: false,
        has_content_changed: false,
        content,
        filename: "js.lock".into(),
    };
    let snapshot = snapshot_from_lockfile(SnapshotFromLockfileParams {
        link_packages: &HashMap::new(),
        lockfile: &lockfile,
        default_tarball_url: registries,
        dedup_equivalent_peer_variants: true,
    })
    .map_err(|e| format!("js.lock: {e}"))?;
    // Without its tarball, a package of another registry would be looked
    // for on the npm registry. is_tarball_url_allowed does not catch one
    // that names the npm registry, which deno_npm always allows.
    for package in &snapshot.as_serialized().packages {
        let nv = &package.id.nv;
        if let Some(registry) = registries.of(&nv.name) {
            let tarball = package
                .dist
                .as_ref()
                .map(|d| d.tarball.as_str())
                .unwrap_or("");
            if !tarball.starts_with(registry) {
                return Err(format!(
                    "js.lock: {nv} is a package of {registry}, but its tarball is {tarball:?}; run udone tidy -u"
                ));
            }
        }
    }
    Ok(NpmResolutionSnapshot::new(snapshot))
}

/// The packages reachable from the requirements; drops what was removed.
fn reachable<'a>(
    snapshot: &'a NpmResolutionSnapshot,
    reqs: &[PackageReq],
) -> Result<BTreeMap<String, &'a NpmResolutionPackage>, String> {
    let mut queue: Vec<NpmPackageId> = Vec::new();
    for req in reqs {
        let package = snapshot
            .resolve_pkg_from_pkg_req(req)
            .map_err(|e| e.to_string())?;
        queue.push(package.id.clone());
    }
    let mut found = BTreeMap::new();
    while let Some(id) = queue.pop() {
        let package = snapshot
            .package_from_id(&id)
            .ok_or_else(|| format!("{} is not in the graph", id.as_serialized()))?;
        if found
            .insert(id.as_serialized().to_string(), package)
            .is_none()
        {
            queue.extend(package.dependencies.values().cloned());
        }
    }
    Ok(found)
}

fn write_lock(
    snapshot: &NpmResolutionSnapshot,
    reqs: &[PackageReq],
    packages: &BTreeMap<String, &NpmResolutionPackage>,
    registries: &Registries,
) -> Result<String, String> {
    let mut lockfile = Lockfile::new_empty("js.lock".into(), false);
    for req in reqs {
        let id = snapshot
            .resolve_pkg_from_pkg_req(req)
            .map_err(|e| e.to_string())?
            .id
            .as_serialized()
            .to_string();
        // The specifier value is the id without the leading "name@".
        let value = &id[req.name.len() + 1..];
        lockfile.insert_package_specifier(JsrDepPackageReq::npm(req.clone()), value.into());
    }
    for (id, package) in packages {
        let (mut dependencies, mut optional) = (Vec::new(), Vec::new());
        for (name, dep) in &package.dependencies {
            let info = NpmPackageDependencyLockfileInfo {
                name: name.clone(),
                id: dep.as_serialized(),
            };
            if package.optional_dependencies.contains(name) {
                optional.push(info);
            } else {
                dependencies.push(info);
            }
        }
        let optional_peers = optional_peer_infos(package);
        let dist = serde_json::to_value(&package.dist).map_err(|e| e.to_string())?;
        lockfile.insert_npm_package(NpmPackageLockfileInfo {
            serialized_id: id.as_str().into(),
            integrity: dist["integrity"].as_str().map(str::to_string),
            dependencies,
            optional_dependencies: optional,
            optional_peers,
            os: package.system.os.clone(),
            cpu: package.system.cpu.clone(),
            // The npm registry's tarball URL follows from the name and version.
            tarball: registries
                .of(&package.id.nv.name)
                .and(dist["tarball"].as_str())
                .map(Into::into),
            deprecated: package.is_deprecated,
            scripts: package.has_scripts,
            bin: package.has_bin,
        });
    }
    Ok(lockfile.as_json_string())
}

fn optional_peer_infos(package: &NpmResolutionPackage) -> Vec<NpmPackageDependencyLockfileInfo> {
    package
        .optional_peer_dependencies
        .iter()
        .filter_map(|name| {
            Some(NpmPackageDependencyLockfileInfo {
                name: name.clone(),
                id: package.dependencies.get(name)?.as_serialized(),
            })
        })
        .collect()
}

/// Parses "name@range", the range written as package.json allows. js.lock stores
/// requirements normalized ("^4" becomes "4"), so that form is returned, to
/// compare and look up with.
fn parse_req(text: &str) -> Result<PackageReq, String> {
    // A name has "@" only first, as in "@scope/name"; a range may have more.
    let at = text
        .get(1..)
        .and_then(|rest| rest.find('@'))
        .map(|i| i + 1)
        .ok_or_else(|| format!("{text}: expected name@range"))?;
    let (name, range) = (&text[..at], &text[at + 1..]);
    let req = PackageReq {
        name: name.into(),
        version_req: VersionReq::parse_from_npm(range).map_err(|e| format!("{text}: {e}"))?,
    };
    PackageReq::from_str_normalized(&req.to_string_normalized()).map_err(|e| format!("{text}: {e}"))
}

pub fn resolve(input: &str) -> Result<String, String> {
    let request: Request = serde_json::from_str(input).map_err(|e| e.to_string())?;
    let reqs = request
        .reqs
        .iter()
        .map(|r| parse_req(r))
        .collect::<Result<Vec<_>, _>>()?;

    let mut snapshot = match &request.lock {
        Some(content) => load_lock(content, &reqs, request.frozen, &request.registries)?,
        None if request.frozen => return Err("js.lock is missing; run udone tidy".into()),
        None => NpmResolutionSnapshot::new(Default::default()),
    };

    // Only ask the registry when the lock does not already answer everything.
    if !reqs.iter().all(|r| snapshot.package_reqs().contains_key(r)) {
        let registry = Registry {
            packuments: request.packuments,
            missing: Default::default(),
        };
        let mut version_resolver = NpmVersionResolver::default();
        if let Some(date) = request.published_before {
            version_resolver.newest_dependency_date_options =
                NewestDependencyDateOptions::from_date(date);
        }
        let result = futures::executor::block_on(snapshot.add_pkg_reqs(
            &registry,
            AddPkgReqsOptions {
                package_reqs: &reqs,
                version_resolver: &version_resolver,
                should_dedup: true,
            },
            None,
        ));
        // A missing packument surfaces as a resolution error, so check it first.
        let missing = registry.missing.take();
        if !missing.is_empty() {
            return Ok(json!({ "missing": missing }).to_string());
        }
        snapshot = result.dep_graph_result.map_err(|e| e.to_string())?;
    }

    let found = reachable(&snapshot, &reqs)?;
    let lock = write_lock(&snapshot, &reqs, &found, &request.registries)?;
    let packages: Vec<Value> = found
        .iter()
        .map(|(id, p)| {
            json!({
                "id": id,
                "name": p.id.nv.name.to_string(),
                "version": p.id.nv.version.to_string(),
                "dist": p.dist,
            })
        })
        .collect();
    Ok(json!({ "packages": packages, "lock": lock }).to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    /// A registry document; every version was published in January 2020 unless
    /// its date is given.
    fn packument(name: &str, versions: &[(&str, &str)]) -> Value {
        let mut all = serde_json::Map::new();
        let mut time = serde_json::Map::new();
        for (version, published) in versions {
            all.insert(
                version.to_string(),
                json!({
                    "version": version,
                    "dist": {
                        "tarball": format!("https://example.test/{name}-{version}.tgz"),
                        "integrity": "sha512-z4PhNX7vuL3xVChQ1m2AB9Yg5AULVxXcg/SpIdNs6c5H0NE8XYXysP+DGNKHfuwvY7kxvUdBeoGlODJ6+SfaPg==",
                    },
                }),
            );
            time.insert(version.to_string(), json!(published));
        }
        let latest = versions.last().expect("at least one version").0;
        json!({ "name": name, "dist-tags": { "latest": latest }, "versions": all, "time": time })
    }

    const OLD: &str = "2020-01-01T00:00:00Z";

    fn run(input: Value) -> Result<Value, String> {
        resolve(&input.to_string()).map(|out| serde_json::from_str(&out).unwrap())
    }

    fn versions(result: &Value) -> Vec<String> {
        result["packages"]
            .as_array()
            .unwrap()
            .iter()
            .map(|p| p["id"].as_str().unwrap().to_string())
            .collect()
    }

    /// The js.lock an install of `reqs` writes against `registry`.
    fn installed(reqs: &[&str], registry: &Value) -> String {
        let result = run(json!({ "reqs": reqs, "packuments": registry })).unwrap();
        result["lock"].as_str().unwrap().to_string()
    }

    #[test]
    fn asks_for_the_registry_documents_it_lacks() {
        let result = run(json!({ "reqs": ["a@^1.0.0"], "packuments": {} })).unwrap();
        assert_eq!(result["missing"], json!(["a"]));
    }

    #[test]
    fn dev_needs_a_lock() {
        let err = run(json!({ "reqs": [], "packuments": {}, "frozen": true })).unwrap_err();
        assert!(err.contains("js.lock is missing"), "{err}");
    }

    #[test]
    fn install_keeps_locked_versions_when_newer_ones_appear() {
        let before = json!({ "a": packument("a", &[("1.0.0", OLD)]) });
        let lock = installed(&["a@^1.0.0"], &before);

        // No registry documents: a satisfied lock must not need any.
        let result = run(json!({ "reqs": ["a@^1.0.0"], "packuments": {}, "lock": lock })).unwrap();

        assert_eq!(versions(&result), ["a@1.0.0"]);
        assert_eq!(result["lock"].as_str().unwrap(), lock);
    }

    #[test]
    fn resolving_without_the_lock_takes_the_newest_version() {
        let registry = json!({ "a": packument("a", &[("1.0.0", OLD), ("1.1.0", OLD)]) });
        let result = run(json!({ "reqs": ["a@^1.0.0"], "packuments": registry })).unwrap();
        assert_eq!(versions(&result), ["a@1.1.0"]);
    }

    #[test]
    fn skips_versions_published_after_the_cutoff() {
        let registry = json!({
            "a": packument("a", &[("1.0.0", OLD), ("1.1.0", "2026-01-01T00:00:00Z")]),
        });
        let result = run(json!({
            "reqs": ["a@^1.0.0"],
            "packuments": registry,
            "publishedBefore": "2025-01-01T00:00:00Z",
        }))
        .unwrap();
        assert_eq!(versions(&result), ["a@1.0.0"]);
    }

    #[test]
    fn dev_rejects_a_dependency_that_is_not_locked() {
        let registry = json!({ "a": packument("a", &[("1.0.0", OLD)]) });
        let lock = installed(&["a@^1.0.0"], &registry);

        let err = run(json!({
            "reqs": ["a@^1.0.0", "b@^1.0.0"],
            "packuments": {},
            "lock": lock,
            "frozen": true,
        }))
        .unwrap_err();

        assert!(
            err.contains("b@") && err.contains("run udone tidy"),
            "{err}"
        );
    }

    // tidy relies on this to declare a package without moving its version.
    #[test]
    fn declaring_a_locked_indirect_dependency_keeps_its_version() {
        let mut parent = packument("p", &[("1.0.0", OLD)]);
        parent["versions"]["1.0.0"]["dependencies"] = json!({ "c": "^1.0.0" });
        let before = json!({ "p": parent, "c": packument("c", &[("1.0.0", OLD)]) });
        let lock = installed(&["p@^1.0.0"], &before);
        let after = json!({
            "p": before["p"],
            "c": packument("c", &[("1.0.0", OLD), ("1.5.0", OLD)]),
        });

        let result = run(json!({
            "reqs": ["p@^1.0.0", "c@^1.0.0"], "packuments": after, "lock": lock,
        }))
        .unwrap();

        assert_eq!(versions(&result), ["c@1.0.0", "p@1.0.0"]);
    }

    #[test]
    fn install_drops_a_removed_dependency() {
        let registry = json!({
            "a": packument("a", &[("1.0.0", OLD)]),
            "b": packument("b", &[("1.0.0", OLD)]),
        });
        let only_a = installed(&["a@^1.0.0"], &registry);
        let both = installed(&["a@^1.0.0", "b@^1.0.0"], &registry);

        let result = run(json!({ "reqs": ["a@^1.0.0"], "packuments": {}, "lock": both })).unwrap();

        assert_eq!(result["lock"].as_str().unwrap(), only_a);
    }

    // js.lock stores normalized requirements, which once made dev reject the
    // lock that install had just written.
    #[test]
    fn dev_accepts_its_own_lock_for_every_way_of_writing_a_requirement() {
        let registry = json!({ "a": packument("a", &[("4.0.0", OLD), ("4.2.1", OLD)]) });
        for range in [
            "^4",
            "~4.2",
            "4",
            "4.x",
            "^4.0.0",
            "4.2.1",
            "=4.2.1",
            "*",
            "",
            ">=4 <5",
            ">= 4.0.0 < 5.0.0",
            "^3 || ^4",
            "4.0.0 - 4.2.1",
            "latest",
        ] {
            let req = format!("a@{range}");
            let req = req.as_str();
            let lock = installed(&[req], &registry);
            let result = run(json!({
                "reqs": [req], "packuments": {}, "lock": lock, "frozen": true,
            }));
            assert!(result.is_ok(), "{req}: {}", result.unwrap_err());
        }
    }

    const JSR: &str = "https://npm.jsr.io/";

    /// A packument of npm.jsr.io, whose tarballs are at its own URLs.
    fn jsr_packument(name: &str, version: &str) -> Value {
        let mut doc = packument(name, &[(version, OLD)]);
        doc["versions"][version]["dist"]["tarball"] =
            json!(format!("{JSR}~/11/{name}/{version}.tgz"));
        doc
    }

    #[test]
    fn the_lock_records_the_tarball_of_another_registry() {
        let registry = json!({
            "@jsr/a__b": jsr_packument("@jsr/a__b", "1.0.0"),
            "c": packument("c", &[("1.0.0", OLD)]),
        });
        let registries = json!({ "@jsr": JSR });
        let first = run(json!({
            "reqs": ["@jsr/a__b@^1.0.0", "c@^1.0.0"], "packuments": registry, "registries": registries,
        }))
        .unwrap();
        let lock = first["lock"].as_str().unwrap();
        let entries: Value = serde_json::from_str(lock).unwrap();
        assert_eq!(
            entries["npm"]["@jsr/a__b@1.0.0"]["tarball"],
            json!(format!("{JSR}~/11/@jsr/a__b/1.0.0.tgz"))
        );
        assert_eq!(
            entries["npm"]["c@1.0.0"]["tarball"],
            Value::Null,
            "the npm registry's follows from the name"
        );

        let result = run(json!({
            "reqs": ["@jsr/a__b@^1.0.0", "c@^1.0.0"], "packuments": {}, "lock": lock,
            "frozen": true, "registries": registries,
        }))
        .unwrap();

        let tarballs: Vec<&str> = result["packages"]
            .as_array()
            .unwrap()
            .iter()
            .map(|p| p["dist"]["tarball"].as_str().unwrap())
            .collect();
        assert_eq!(
            tarballs,
            [
                format!("{JSR}~/11/@jsr/a__b/1.0.0.tgz"),
                "https://registry.npmjs.org/c/-/c-1.0.0.tgz".to_string(),
            ]
        );
    }

    #[test]
    fn a_lock_may_not_send_a_package_of_another_registry_elsewhere() {
        let registry = json!({ "@jsr/a__b": jsr_packument("@jsr/a__b", "1.0.0") });
        let registries = json!({ "@jsr": JSR });
        let first = run(json!({
            "reqs": ["@jsr/a__b@^1.0.0"], "packuments": registry, "registries": registries,
        }))
        .unwrap();
        let lock = first["lock"].as_str().unwrap();
        for (tarball, want) in [
            (
                Value::String("https://evil.test/a__b.tgz".into()),
                "tarball",
            ),
            (Value::Null, "run udone tidy -u"),
            (
                Value::String("https://registry.npmjs.org/@jsr/a__b/-/a__b-1.0.0.tgz".into()),
                "run udone tidy -u",
            ),
        ] {
            let mut edited: Value = serde_json::from_str(lock).unwrap();
            edited["npm"]["@jsr/a__b@1.0.0"]["tarball"] = tarball;
            if edited["npm"]["@jsr/a__b@1.0.0"]["tarball"].is_null() {
                edited["npm"]["@jsr/a__b@1.0.0"]
                    .as_object_mut()
                    .unwrap()
                    .remove("tarball");
            }

            let err = run(json!({
                "reqs": ["@jsr/a__b@^1.0.0"], "packuments": {}, "lock": edited.to_string(),
                "frozen": true, "registries": registries,
            }))
            .unwrap_err();

            assert!(err.contains(want), "{err}");
        }
    }
}
