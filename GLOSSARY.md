# Monogrove

Monogrove supports dependency review across JavaScript projects.

## Language

**Dependency review**:
An assessment of the packages used by selected projects, covering known security problems and package updates worth considering. A review informs a decision; it does not itself authorize changes.
_Avoid_: Automatic updating

**Security fix**:
A proposed dependency change that resolves known vulnerability findings. Distinct from adopting a release for additional benefits.

**Upgrade opportunity**:
A package release worth considering for its notable changes or maintenance benefits. It can be investigated or deferred independently of a security fix.
_Avoid_: Required update

**Upgrade investigation**:
A user-directed examination of a potential upgrade, scoped to one selected project or a small group. Monogrove supplies a prompt for the user's local shell.
_Avoid_: Automatic migration, managed agent run

**Release deferral**:
A decision to postpone consideration of a particular release for selected projects. It does not suppress newly discovered security findings.
_Avoid_: Security exception

**Incomplete check**:
A dependency check whose coverage is limited by unavailable information, unsupported input or an intentional privacy restriction. It cannot establish that unchecked dependencies have no known vulnerabilities.
_Avoid_: Secure, up to date

**Dependencies updated**:
A result in which the selected dependency changes have been applied and resolved versions and advisories rechecked. It does not establish that the application works afterwards.
_Avoid_: Application verified
