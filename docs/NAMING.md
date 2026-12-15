# Naming VMs and templates

A strong recommendation for every project that makes VMs with vmtool. vmtool
does not enforce it, and nothing should check it in code: a name that breaks
it still works. Following it keeps a host's list readable when several
projects and several people share it, and lets a name say at a glance what a
VM is for. The name only needs to be unique and say which project and kind it
belongs to. Who made it, why, and under which claim always goes in the VM's
`--comment`, not in the name.

## The shape

Lowercase letters, digits and `-` only, starting with a letter, and short
enough to be the guest's hostname (63 characters at most; a VM's name becomes
its hostname). Parts are joined with `-`, in this order:

| What | Pattern | Example |
|---|---|---|
| A template | `<project>-<kind>[-<role>]-v<N>` | `proj-ci-v3`, `proj-lab-hub-v2` |
| A throwaway clone for one run | `<project>-<kind>-<YYYYMMDDHHMM>-<rand4>` | `proj-ci-202601150310-a3f9` |
| The VMs of a kept environment | `<project>-<env>-<role>` | `proj-lab-hub`, `proj-lab-m1` |
| A second environment beside it | `<project>-<env><letter>-<role>` | `proj-labb-hub`, `proj-labb-m1` |
| A long-lived machine of a deployment | `<hostname>-<role><N>` | `hv1-m1` |

- **`<project>`** is the project's full name, not an abbreviation: `proj`,
  never `p`.
- **`<kind>`** says what the VM is for: `ci`, `gate`, `lab`, `minio`, `build`,
  `win11`.
- **`<role>`** names one VM of a set: `hub`, `s3`, `files`, `m1`.
- **`v<N>`** counts a template's versions from 1. A rebuilt template takes
  the next number, and the older one stays until nothing clones it.
- **`<env>`** names a kept environment (`lab`, `staging`). A second copy on the
  same host takes a letter (`labb`, `labc`), so several environments can
  share one host without their VMs, networks or settings colliding.
- **`<YYYYMMDDHHMM>-<rand4>`** makes a throwaway clone's name unique; the
  four random characters keep two runs started in the same minute apart.

## Existing names

Existing VMs and templates keep their names until they are next rebuilt.
Nothing is renamed only to follow this page.
