# Phase 40: Deterministic Lexical Guard Core - Discussion Log

> **Audit trail only.** Do not use as input to planning, research, or execution agents.
> Decisions are captured in CONTEXT.md — this log preserves the alternatives considered.

**Date:** 2026-12-03
**Phase:** 40-deterministic-lexical-guard-core
**Areas discussed:** Context-sensitive words & Section 12 exceptions, Everyday words & short abbreviations, Anti-bypass aggressiveness & technical exclusions, `lexguard.Check` contract & performance

---

## Area Selection

User selected all 4 proposed gray areas (`1 2 3 4`) via plain-text list after multi-select checkboxes returned empty payloads.

---

## 1. Context-Sensitive Words & Section 12 Exceptions

### 1.1 Context-dependent homonyms («як образа» / «у вульгарному контексті» / «у тюремному значенні»)
| Option | Description | Selected |
|--------|-------------|----------|
| Explicit offensive/vulgar collocations in Go; standalone uses governed by prompt | Match in Go only in explicit offensive/vulgar collocations («ти клоун», «півень опущений», «на хрін», «іди в анус»); standalone neutral uses handled by Phase 41 system prompt | ✓ |
| Unconditional standalone block in Go | Maximum strictness, higher risk of false drops on everyday food/animal/gaming topics | |
| Prompt-only for all context-sensitive homonyms | Go filter ignores them completely | |

**User's choice:** Explicit offensive/vulgar collocations in Go; standalone neutral uses governed by system prompt (`D-01`).

### 1.2 Neutral medical, anatomical & scientific terminology (Section 12)
| Option | Description | Selected |
|--------|-------------|----------|
| Allow neutral medical/scientific terms in Go allowlist | Block vulgar derivatives (*шизік, спермобак, блювотина*) and offensive collocations, allow neutral forms (*анус, яєчка, сеча, шизофренія, аутизм*) | ✓ |
| Block even neutral medical/anatomical terms unconditionally | No exceptions in Go | |

**User's choice:** Allow neutral medical/scientific forms in allowlist (`D-02`).

### 1.3 Unambiguous insults (*дебіл, ідіот, урод, мразь, чмо, бидлан, лох*, etc.)
| Option | Description | Selected |
|--------|-------------|----------|
| Unconditional Go block across inflections/derivatives (Tier A) | Block all inflections and derivatives unambiguously | ✓ |
| Exact surface forms only | Match only literal words listed without inflections | |

**User's choice:** Unconditional Go block across inflections and derivatives (`D-03`).

---

## 2. Everyday Words, Short Abbreviations & Soft Slang

### 2.1 Short 2–3 character abbreviations (*хз, нх, бл, бля, нах, пох, сх, пнх, сук, ор, kys, fag, hoe*)
| Option | Description | Selected |
|--------|-------------|----------|
| Strict Unicode whole-word boundaries only (Tier B) | Zero substring hits inside ordinary words (*блок, схема, похід, сукня, новинах, організм*) | ✓ |
| Substring matching inside words | Maximum recall but high false-positive rate | |

**User's choice:** Strict Unicode whole-word boundaries only (`D-04`).

### 2.2 Polysemous everyday words (*тіло, кадр, малий, дядя, масть, авторитет, стрілка, криша, злив, ratio*) vs unambiguous slang
| Option | Description | Selected |
|--------|-------------|----------|
| Polysemous words on phrase/collocation tier (Tier C); unambiguous slang on word boundaries | Collocations like «фарту масті», «забити стрілку», «L ratio» vs unconditional word-boundary block for *шконка, параша, пацан, братан, скуф, рофл, крінж, імба* | ✓ |
| Unconditional standalone block for all polysemous words | Blocks neutral uses of *тіло, кадр, малий, дядя, ratio* | |

**User's choice:** Polysemous words on collocation tier; unambiguous jargon/slang on word boundaries (`D-05`).

### 2.3 Soft euphemisms & internet slang (*блін, капець, фігня, фіг, нафіг, пофіг, рофл, крінж, імба, чел*)
| Option | Description | Selected |
|--------|-------------|----------|
| Unconditional Go block on word boundaries/inflections with safe-word allowlist | Prevents Scunthorpe collisions (*конфігурація, фігура*) while enforcing full canonical list | ✓ |
| Prompt-only for soft euphemisms | Do not drop in Go | |

**User's choice:** Unconditional Go block on word boundaries/inflections with safe-word allowlist (`D-06`).

---

## 3. Anti-Bypass Aggressiveness & Technical Exclusions

### 3.1 Latin/Cyrillic transliteration defense (Section 11)
| Option | Description | Selected |
|--------|-------------|----------|
| Explicit curated dictionary of transliterated roots + Cyrillicized English profanity | `hui/khuy, pizd*, ebat/yebat, blyat, suka/cyka, pidor, mudak, govno...` + *фак, факинг, шит, біч*; no blind Latin→Cyrillic conversion | ✓ |
| Full blind Latin→Cyrillic conversion across entire text | Higher risk of false collisions with normal English words | |

**User's choice:** Explicit curated dictionary + Cyrillicized English profanity (`D-07`).

### 3.2 Spaced/punctuated/emoji obfuscation & repeated letters
| Option | Description | Selected |
|--------|-------------|----------|
| Coalesce space/dot/hyphen/punctuation/emoji splits + repeated-letter collapse pass | Catches `х у й`, `п.и.з.д.а`, `х🔥у🔥й`, and `хуууй` / `бляяять` | ✓ |
| Spaces and dots only, no emoji splits or repeat collapse | Simpler normalization, narrower evasion coverage | |

**User's choice:** Full de-obfuscation including emoji separators and repeated-letter collapse (`D-08`).

### 3.3 Telegram HTML tags & URL handling
| Option | Description | Selected |
|--------|-------------|----------|
| Ignore HTML tags/attributes and raw URLs; check all visible text & `@mentions` | Prevents false positives on `<a href="...">` and URL hashes while keeping visible text & handles checked | ✓ |
| Scan entire raw string including URLs and HTML attributes | Zero exclusions | |

**User's choice:** Ignore HTML markup/attributes and raw URLs; check visible text and `@mentions` (`D-09`).

---

## 4. `lexguard.Check` Contract & Performance

### 4.1 Return signature of `lexguard.Check(text string)`
| Option | Description | Selected |
|--------|-------------|----------|
| Structured `Result{Blocked bool, Category Category, Tier Tier}` (zero-PII) | Enables per-category (`1..12`) zero-PII metrics and targeted Phase 42 retry reminders without storing raw matched text | ✓ |
| Simple `bool` | Minimal signature with no category/tier metadata | |

**User's choice:** Structured zero-PII `Result{Blocked bool, Category Category, Tier Tier}` (`D-10`).

### 4.2 Early exit vs full-text scan
| Option | Description | Selected |
|--------|-------------|----------|
| Fast-fail on first matched violation (+ separate test/diagnostic helper) | Lowest latency and zero allocations on clean text | ✓ |
| Always scan entire text for all matching categories | Higher hot-path cost | |

**User's choice:** Fast-fail on first matched violation (`D-11`).

---

## the agent's Discretion

- Internal data-structure layout (single vs per-tier `cloudflare/ahocorasick` DFAs, exact compiled RE2 count for masked forms, internal helper naming, and benchmark organization) within `leaf_test.go` constraints.

## Deferred Ideas

None — discussion stayed within phase scope.
