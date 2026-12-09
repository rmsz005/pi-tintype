# 0007. Apache-2.0 for ocellus and tintype

* Status: Accepted
* Date: 2026-10-02

## Context

Both projects are meant to be published and built into other people's tools.
Video is a patent-heavy field. See RFD 0003 for the options compared.

## Decision

* Both repositories are licensed under the Apache License 2.0 (`LICENSE`,
  `NOTICE`).
* Contributors sign off their commits (DCO, `git commit -s`; see
  `CONTRIBUTING.md`), which keeps relicensing or dual-licensing possible
  later. Enforced in CI once the repositories accept outside contributions.

## Consequences

* Anyone may use, modify and ship the code, including in closed products, with
  attribution; contributors grant a patent licence and lose it if they sue
  over the project's patents.
* No protection against a closed, hosted fork of tintype; accepted in favour
  of adoption.
