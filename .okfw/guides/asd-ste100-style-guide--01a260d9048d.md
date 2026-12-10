---
x-okfw-id: "01a260d9-048d-7ca6-9ed7-e46c70dc062a"
title: "ASD-STE100 style guide"
type: "Guide"
tags:
  - "style"
  - "ste"
x-okfw-created: "2026-12-10T10:46:04-06:00"
x-okfw-timestamp: "2026-12-10T10:46:04-06:00"
description: "The ASD-STE100 rules for OpenMiso documents and code comments, and the lexiscope gate."
---

# ASD-STE100 style guide

## Rules

- Write a procedure sentence with a maximum of 20 words. Write a description sentence with a maximum of 25 words.
- Write one instruction in each sentence.
- Use the active voice.
- Use each word only as the dictionary approves it.
- Use the same term for the same thing each time.
- A Go doc comment starts with the name of the identifier.

## Tool

`zmake lint-docs` runs lexiscope. It checks Markdown files, the OKF wiki concepts and the Go comments.

## Technical terms

Add each project technical term to the `--allow-term` list in `scripts/lint-docs.sh`. Examples: namespace, partition, intention, catalog, gossip, datacenter.

## Dictionary

ASD owns the ASD-STE100 dictionary. Do not copy its text into this repository.

Related: [ADR-0005](/decisions/adr-0005-build-system-and-quality-gates--01a260d90434.md), [ADR-0010](/decisions/adr-0010-remove-the-website-and-the-old-documents-and-write-ste-documents--01a260d9044e.md).
