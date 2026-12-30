//! What the sandbox's image has to be for a harness to run in it. Any image can
//! be named, and nobody looks at it before. In one that is not fit, the runner
//! runs nothing, says why, and makes nothing in the home: that would belong to
//! the user of that image, and the session could not go on with one that is fit.

use std::env;
use std::fs;
use std::os::unix::fs::MetadataExt;
use std::path::Path;

/// The variable in which the image names its harness.
pub(crate) const HARNESS_COMMAND: &str = "AVIARY_HARNESS_COMMAND";

/// Returns why no harness can run in the image with the session's home, if none
/// can.
pub(crate) fn fit() -> Result<(), String> {
    if env::var_os(HARNESS_COMMAND).is_none_or(|command| command.is_empty()) {
        return Err(format!(
            "the sandbox's image is no harness image: it does not set {HARNESS_COMMAND}"
        ));
    }
    // SAFETY: getuid only reads the ID of the process.
    let user = unsafe { libc::getuid() };
    // Root has no capabilities in the sandbox, and cannot be confined.
    if user == 0 {
        return Err(
            "the sandbox's image runs as root: a harness image needs another user, such as UID 10000"
                .into(),
        );
    }
    let home = env::var_os("HOME").unwrap_or_default();
    // The runner made it when the session began.
    match fs::symlink_metadata(Path::new(&home).join("workspace")) {
        Ok(made) if made.uid() != user => Err(format!(
            "the sandbox's image runs as UID {user}, and the session's files belong to UID {}, the user of the image before",
            made.uid()
        )),
        _ => Ok(()),
    }
}
