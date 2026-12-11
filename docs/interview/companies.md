# Target companies

!!! info "About this page"
    Compiled from public job boards and company pages in November 2026. It
    may already be outdated: job ads change, close and get rewritten. Every
    claim links to its source. **Unverified** marks anything the sources
    didn't confirm, including every interview process that isn't published.
    Check the live listing, and ask the recruiter, before you tailor your
    prep to a role.

The 25 companies from your job search, how many times each came up, and
where.

| Company | Seen | Platforms | Locations | Cluster |
|---|---:|---|---|---|
| Money Forward | 4 | TokyoDev, Japan Dev | Tokyo, Kyoto | [Fintech](#fintech) |
| Mujin | 4 | Japan Dev | Tokyo | [Streaming, IoT](#streaming-iot) |
| Xoriant | 4 | Naukri | Bengaluru, Pune, Chennai | [IT services](#it-services) |
| Datamatics Technologies | 4 | NaukriGulf | Riyadh, Jeddah, Dammam/Khobar | [IT services](#it-services) |
| TECH CREW | 4 | TokyoDev, Japan Dev | Tokyo, remote | [Other SaaS](#other-saas) |
| Infosys | 3 | Naukri | Bengaluru | [IT services](#it-services) |
| Rased | 3 | NaukriGulf | Riyadh | [Fintech](#fintech) |
| Recursive | 3 | TokyoDev | Tokyo | [LLM and AI](#llm-ai) |
| Aziro (MSys Technologies) | 2 | Naukri | Bengaluru, Pune | [IT services](#it-services) |
| Barracuda Networks | 2 | Naukri | Bengaluru | [Security](#security) |
| Cisco | 2 | Naukri | Bengaluru | [Kubernetes](#kubernetes) |
| Cybozu | 2 | TokyoDev, Japan Dev | Tokyo | [Kubernetes](#kubernetes) |
| Farsighted Systems | 2 | Naukri | Pune | [IT services](#it-services) |
| HENNGE | 2 | TokyoDev, Japan Dev | Tokyo | [Security](#security) |
| HungerStation | 2 | NaukriGulf | Riyadh | [Other SaaS](#other-saas) |
| Infostellar | 2 | TokyoDev | Tokyo | [Streaming, IoT](#streaming-iot) |
| JioHotstar | 2 | Naukri | Bengaluru | [Streaming, IoT](#streaming-iot) |
| LegalOn Technologies | 2 | TokyoDev | Tokyo | [LLM and AI](#llm-ai) |
| MNJ Software | 2 | Naukri | Remote (India) | [IT services](#it-services) |
| OneBullEx | 2 | NaukriGulf | Dubai | [Fintech](#fintech) |
| PayPay | 2 | TokyoDev | Tokyo | [Fintech](#fintech) |
| PayPay Securities | 2 | TokyoDev | Tokyo | [Fintech](#fintech) |
| THECOO | 2 | TokyoDev | Tokyo | [Other SaaS](#other-saas) |
| Xllent Corporate Services | 2 | Naukri | Bengaluru | [IT services](#it-services) |
| Zensar | 2 | Naukri | Bengaluru, Hyderabad, Pune | [IT services](#it-services) |

## Patterns {#patterns}

The sources for each point are in the company sections below.

Coding tests come early
:   Mujin lists a take-home coding test, HENNGE an online coding challenge,
    and Recursive a pair-programming interview. The
    [take-home playbook](take-home.md) covers all three formats.

Kubernetes and platform Go keeps recurring : Cisco's Bengaluru roles are
about operators and CRDs. Cybozu's Go role wants Kubernetes and gRPC, and
Mujin has a cloud platform role. Zensar and MNJ Software list Kubernetes,
and HungerStation, THECOO and LegalOn run on it. Days 38 and 43 and [drill
5](extra-drills.md#drill-5) matter for most of the list, not just the
platform cluster.

Fintech matches the capstone
:   Money Forward, PayPay, PayPay Securities, OneBullEx and possibly Rased.
    `payd`'s ledger, idempotency keys and outbox are exactly the
    conversation these teams have. Lead with the
    [walkthrough](walkthrough.md).

Not every listing is a Go job : The Datamatics listings checked are .NET.
PayPay's core banking role is Java and Kotlin, and PayPay Securities lists
PHP and Java. Go couldn't be confirmed for Xoriant, Infosys, Barracuda,
Xllent or Farsighted. Confirm the stack with the recruiter before you spend
prep time. The service concepts transfer either way.

Language and residency rules vary
:   TECH CREW wants business Japanese and Japan residence, THECOO business
    Japanese and English, Recursive candidates already living in Japan.
    Mujin says no Japanese is needed. Money Forward and Cybozu ask for
    business-level or professional English.

---

## Fintech, payments and trading {#fintech}

The cluster closest to `payd`. Expect design questions about ledgers,
idempotency, consistency under concurrency and event delivery.

### Money Forward {#money-forward}

Tokyo and Kyoto · 4 listings on TokyoDev and Japan Dev.

- **Interview process: Unverified.** Not found in public sources.
- **Roles and stack.**
    - *Tech Lead/Senior Backend Engineer (Go), Communication Platform*: six
      or more years of Go, microservices and web APIs, AWS, SQL and data
      modeling, and automated testing. Kafka or event-driven experience and
      DDD are listed as pluses. Business-level English, roughly JPY
      7.0–11.0M
      ([TokyoDev](https://www.tokyodev.com/companies/moneyforward/jobs/senior-backend-engineer-go-communication-platform-department-ppd-tokyo)).
    - *Golang Software Engineer* on post-payment services between businesses
      ([Japan Dev](https://japan-dev.com/jobs/money-forward/money-forward-golang-software-engineer-xx2dqi)).
    - *Backend Developer (Go)* for Money Forward X
      ([HRMOS](https://hrmos.co/pages/moneyforward/jobs/2174353643180318756)).
    - Japan Dev's company page describes an English-first engineering
      organization and the remote-work policy
      ([Japan Dev](https://japan-dev.com/companies/money-forward)). TokyoDev's
      company page mentions a platform engineering lead building internal
      developer platform tools in Go and TypeScript
      ([TokyoDev](https://www.tokyodev.com/companies/money-forward)).
- **Prioritize.** Days [28](../course/day-28.md), [32](../course/day-32.md)
  and [35](../course/day-35.md) Kafka is a listed plus, so the outbox and
  consumer-group material pays off. Then Day [25](../course/day-25.md) for
  service resilience, [drill 1](extra-drills.md#drill-1) and the
  [walkthrough](walkthrough.md).

### PayPay {#paypay}

Tokyo · 2 listings on TokyoDev.

- **Interview process: Unverified.**
- **Roles and stack.** TokyoDev's company page says PayPay handles more
  than 1,000 transactions per second, calls the team English-friendly, and
  puts non-Japanese engineers at about half
  ([TokyoDev](https://www.tokyodev.com/companies/paypay)). A 2020 company
  blog post describes around 200 microservices on Kubernetes
  ([PayPay blog](https://blog.paypay.ne.jp/en/paypays-diverse-engineering-teams-achieve-scale-speed-and-reliability/)).
  The *Backend Engineer (Core Banking & Product Features)* listing is Java
  and Kotlin with Spring Boot, MySQL/Aurora, DynamoDB, Kafka, Redis,
  Docker/Kubernetes, ArgoCD and AWS
  ([TokyoDev](https://www.tokyodev.com/companies/paypay/jobs/backend-engineer-core-banking-product-features)).
  Go isn't listed for that role, but Kafka, Redis, idempotency and
  microservice resilience all carry over.
- **Prioritize.** Days [28](../course/day-28.md), [32](../course/day-32.md),
  [35](../course/day-35.md) and [19](../course/day-19.md).
  [drill 1](extra-drills.md#drill-1). Be ready to compare Go's GC and
  goroutines with the JVM's, since the role you'd interview against may
  not be Go.

### PayPay Securities {#paypay-securities}

Tokyo · 2 listings on TokyoDev.

- **Interview process: Unverified.**
- **Roles and stack.** An in-house brokerage offering ¥100 fractional
  trading and 24/7 order matching, moving to cloud-native microservices. The
  listed jobs are PHP, Java, Spring Boot and MySQL, plus AWS infrastructure
  ([TokyoDev](https://www.tokyodev.com/companies/paypay-securities)). Go for
  these roles: **Unverified**.
- **Prioritize.** [Drill 2](extra-drills.md#drill-2) (order matching),
  Days [13](../course/day-13.md), [28](../course/day-28.md) and
  [35](../course/day-35.md).

### OneBullEx {#onebullex}

Dubai · 2 listings on NaukriGulf.

- **Interview process: Unverified.**
- **Roles and stack.** Its Greenhouse job board describes an AI-oriented
  crypto futures trading platform
  ([Greenhouse](https://job-boards.eu.greenhouse.io/onebullex/jobs/4953298101)).
  A press piece describes it as regulated by the DIFC, with automated
  execution built into the exchange
  ([Bitcoinist](https://bitcoinist.com/onebullex-integrates-ai-powered-strategy-creation-and-automated-execution-into-a-unified-futures-exchange-architecture/)).
  Treat press coverage as the company's own framing. Go stack:
  **Unverified**.
- **Prioritize.** [Drill 2](extra-drills.md#drill-2), Days
  [13](../course/day-13.md), [19](../course/day-19.md) and
  [25](../course/day-25.md).

### Rased {#rased}

Riyadh · 3 listings on NaukriGulf.

- **Which company: Unverified.** The name is ambiguous. One candidate is
  Rasēd, a Riyadh AI fraud-detection fintech focused on real-time digital
  fraud prevention, which raised a pre-seed round
  ([Middle East AI News](https://www.middleeastainews.com/p/riyadh-based-rased-raises-pre-seed)).
  Another is RASED Solutions, a Saudi software and cybersecurity company
  ([rasedsolutions.com](https://rasedsolutions.com/)). Which one posted the
  roles isn't confirmed.
- **Interview process and stack: Unverified.**
- **Prioritize.** If it's the fraud startup: the risk fan-out (Days
  [13](../course/day-13.md), [16](../course/day-16.md),
  [25](../course/day-25.md)), rate limits and Redis (Day
  [32](../course/day-32.md)), and [drill 1](extra-drills.md#drill-1). If
  it's RASED Solutions, prepare as for the
  [security cluster](#security), with [drill 7](extra-drills.md#drill-7).

---

## Kubernetes and platform {#kubernetes}

Go is the language of Kubernetes, and these roles are about building on it:
operators, controllers, multi-tenant platforms. See also Mujin's cloud
platform role under [Streaming, IoT](#mujin).

### Cybozu {#cybozu}

Tokyo · 2 listings on TokyoDev and Japan Dev.

- **Interview process: Unverified.**
- **Roles and stack.** *Senior Backend Engineer, Microservices (Go)*:
  OAuth2/OIDC, gRPC, Kubernetes and distributed databases, with services on
  Google Cloud. It asks for five or more years of B2B development, hands-on
  Go, Kubernetes, CI/CD and professional English. gRPC, Istio/Envoy and
  OAuth2/OIDC/SCIM/SAML are desirable. JPY 10–12M ([Cybozu
  careers](https://cybozu.co.jp/recruit/entry/career/senior-backend-engineer-microservices-go.html)).
  Cybozu recruits globally into English-language development teams ([Cybozu
  global
  recruitment](https://cybozu.co.jp/en/company/careers/globalrecruitment/)).
  Its GitHub organization publishes Go Kubernetes operators and data-center
  tooling ([github.com/cybozu-go](https://github.com/cybozu-go)). Examples
  are the moco MySQL operator, the cke Kubernetes engine, the sabakan
  network boot server and the meows GitHub Actions runner controller.
  Reading one of those reconcile loops before the interview is cheap and
  specific.
- **Prioritize.** [Drill 5](extra-drills.md#drill-5) (controllers),
  [drill 7](extra-drills.md#drill-7) (mTLS and OIDC), Days
  [25](../course/day-25.md), [38](../course/day-38.md) and
  [41](../course/day-41.md).

### Cisco {#cisco}

Bengaluru · 2 listings on Naukri. Cisco is networking and security too, but
the Go roles found are platform work.

- **Interview process: Unverified.**
- **Roles and stack.**
    - *Platform Software Engineer - GoLang, Kubernetes*
      ([Cisco careers](https://careers.cisco.com/ca/fr/job/CISCISGLOBAL2030292EXTERNALFRCA/Platform-Software-Engineer-GoLang-Kubernetes-4-8-yrs)).
    - *Software Engineer - Golang/Python, Kubernetes cluster management,
      Operators, CRDs* for the Kubernetes-based Nexus Dashboard, with
      PostgreSQL, OpenSearch and Kafka
      ([Cisco careers](https://careers.cisco.com/global/en/job/CISCISGLOBAL2019431EXTERNALENGLOBAL/Software-Engineer-Golang-Python-Kubernetes-Cluster-Management-Operators-CRDs-Cloud-Infrastructure-8-10-Years)).
    - *Software Engineer - Golang, AWS, K8s, Microservices*
      ([Cisco careers](https://careers.cisco.com/global/en/job/CISCISGLOBAL2031415EXTERNALENGLOBAL/Software-Engineer-Golang-AWS-K8-s-Microservices-7-to-11-Years-Bangalore)).
- **Prioritize.** [Drill 5](extra-drills.md#drill-5), Days
  [16](../course/day-16.md), [35](../course/day-35.md) (Kafka),
  [38](../course/day-38.md) and [41](../course/day-41.md).
  [drill 7](extra-drills.md#drill-7) for the security side.

---

## Streaming, IoT and real-time {#streaming-iot}

High fan-out, long-lived connections, telemetry and backpressure. The
scheduler and netpoller days carry these interviews.

### JioHotstar {#jiohotstar}

Bengaluru · 2 listings on Naukri.

- **Interview process: Unverified.**
- **Roles and stack.** *Senior Software Development Engineer (GoLang)*:
  billions of requests a day and very low-latency video streaming. The role
  covers REST APIs, choosing between SQL and NoSQL data models, goroutine
  and channel patterns, benchmarking and hunting bottlenecks. Six or more
  years ([Built
  In](https://builtin.com/job/senior-software-development-engineer-golang/7521143)).
  The Disney+ Hotstar engineering blog covers scaling infrastructure to 59M
  concurrent streams ([Hotstar
  blog](https://blog.hotstar.com/scaling-infrastructure-for-millions-from-challenges-to-triumphs-part-1-6099141a99ef)),
  and InfoQ wrote up their ad-decisioning flow
  ([InfoQ](https://www.infoq.com/news/2026/08/jiohotstar-ad-decisioning-flow/)).
  Read both before the design round.
- **Prioritize.** [Drill 3](extra-drills.md#drill-3) (live fan-out), Days
  [10](../course/day-10.md) (profiling, allocation budgets),
  [13](../course/day-13.md), [16](../course/day-16.md) and
  [41](../course/day-41.md).

### Infostellar {#infostellar}

Tokyo · 2 listings on TokyoDev.

- **Interview process: Unverified.**
- **Roles and stack.** Infostellar runs StellarStation, a cloud platform for
  satellite ground stations. TokyoDev lists a job building ground-station
  software in Go and MQTT with RF and SDR integration
  ([TokyoDev](https://www.tokyodev.com/companies/infostellar)). Its GitHub
  organization has Go CLIs plus the StellarStation API definitions with
  generated Go stubs
  ([github.com/infostellarinc](https://github.com/infostellarinc)). Skim the
  API definitions before an interview to see how they shape their APIs.
- **Prioritize.** [Drill 4](extra-drills.md#drill-4) (telemetry
  ingestion), Days [13](../course/day-13.md), [22](../course/day-22.md)
  (TCP, deadlines, `io`), [25](../course/day-25.md) and
  [35](../course/day-35.md).

### Mujin {#mujin}

Tokyo · 4 listings on Japan Dev.

- **Interview process.** Japan Dev's company page lists resume screening, a
  take-home coding test, an HR interview, a technical interview, then a
  culture and team-fit interview ([Japan
  Dev](https://japan-dev.com/companies/mujin)). Japan Dev marks the page as
  not verified with the company.
- **Roles and stack.** *Senior Backend Software Engineer (Go)* for Mujin
  Portal, a cloud product for managing fleets of connected robot
  controllers. The stack is Go, GraphQL APIs, PostgreSQL and data modeling.
  The work covers syncing and storing data from controllers, secure remote
  access, and auth with multi-tenant access control. Concurrent and async
  programming, GraphQL/WebSockets, OAuth 2.0/OIDC, Kubernetes, AWS and IoT
  are preferred. No Japanese required. JPY 8–12M ([Japan
  Dev](https://japan-dev.com/jobs/mujin/mujin-backend-software-engineer-go-obvahu)).
  The same company page also lists a *Senior Cloud Platform Engineer (Go,
  Kubernetes)* role ([Japan Dev](https://japan-dev.com/companies/mujin)).
- **Prioritize.** The [take-home playbook](take-home.md) first, then
  [drill 4](extra-drills.md#drill-4), Days [7](../course/day-07.md)
  (interfaces and state machines), [28](../course/day-28.md) and
  [38](../course/day-38.md). For the platform role, add
  [drill 5](extra-drills.md#drill-5).

---

## Security and networking {#security}

Identity, access control and traffic inspection. Expect questions on TLS,
tokens, rate limiting and availability targets. Cisco is filed under
[Kubernetes](#cisco). RASED Solutions, if it's the poster, would fit here
(see [Rased](#rased)).

### HENNGE {#hennge}

Tokyo · 2 listings on TokyoDev and Japan Dev.

- **Interview process.** Two published versions that differ slightly:
    - Japan Dev: an online coding test, then three or four online team
      interviews. Experienced hires may then do a 2–3 day or two-week trial.
      Last comes a board member interview. Backends are mainly Python or Go,
      as microservices on AWS with some GCP ([Japan
      Dev](https://japan-dev.com/companies/hennge)).
    - TokyoDev, for *Senior Software Developer (Go)*: an online coding
      challenge, a casual HR interview, two or three engineer interviews,
      then a CEO interview
      ([TokyoDev](https://www.tokyodev.com/companies/hennge/jobs/senior-software-engineer-go)).
- **Roles and stack.** The Go role works on HENNGE One, a cloud security
  suite (access control, email filtering, storage, archiving). It has a
  99.9% SLA on a fault-tolerant distributed deployment. It asks for three or
  more years of Go, CI/CD and AWS. JPY 7.5–12M
  ([TokyoDev](https://www.tokyodev.com/companies/hennge/jobs/senior-software-engineer-go)).
- **Prioritize.** The [take-home playbook](take-home.md) for the coding
  challenge, [drill 7](extra-drills.md#drill-7), Days
  [22](../course/day-22.md) (auth, rate limiting, timeouts),
  [25](../course/day-25.md) and [38](../course/day-38.md).

### Barracuda Networks {#barracuda}

Bengaluru · 2 listings on Naukri.

- **Interview process: Unverified.**
- **Roles and stack.** A cybersecurity company covering email, network,
  data and application protection plus XDR. The Bengaluru engineering roles
  seen include Python, C/C++ networking and PHP/OAuth, with a WAF team
  ([Talent500](https://talent500.com/jobs/barracuda/software-engineer-ii-bangalore-T500_BRD_oBwkzfwK/)).
  Go: **Unverified**. If the Go angle doesn't hold up, the C/C++ networking
  roles fit your background directly.
- **Prioritize.** Days [13](../course/day-13.md) (netpoller),
  [22](../course/day-22.md) (TCP, HTTP, rate limiting) and
  [25](../course/day-25.md). [drill 7](extra-drills.md#drill-7).

---

## LLM and AI backends {#llm-ai}

Backends that call models: streaming responses, cost and latency
budgets, retrieval pipelines.

### Recursive {#recursive}

Tokyo · 3 listings on TokyoDev.

- **Interview process.** A first interview with the hiring team, a
  pair-programming interview, an interview with the engineering team, then a
  final round with leadership
  ([TokyoDev](https://www.tokyodev.com/companies/recursive/jobs/software-engineer)).
- **Roles and stack.** A Tokyo AI consulting firm. The *Software Engineer*
  role covers LLM prompt and orchestration pipelines, RAG data pipelines and
  vector stores. It also covers fast fault-tolerant backend APIs,
  benchmarking latency and cost, and cloud on GCP, AWS or Azure. It asks for
  a systems language such as Python, Go, Java, C++ or Rust, and candidates
  must already live in Japan
  ([TokyoDev](https://www.tokyodev.com/companies/recursive/jobs/software-engineer)).
- **Prioritize.** The pair-programming section of the
  [take-home playbook](take-home.md#pair-programming),
  [drill 6](extra-drills.md#drill-6), Days [16](../course/day-16.md),
  [22](../course/day-22.md) and [25](../course/day-25.md).

### LegalOn Technologies {#legalon}

Tokyo · 2 listings on TokyoDev.

- **Interview process: Unverified.**
- **Roles and stack.** LegalOn publishes its stack: Go, Python, TypeScript
  and Java. Connect and gRPC with Protocol Buffers (Protovalidate) and the
  Buf Schema Registry. Sqlc. Testcontainers. AlloyDB for PostgreSQL and
  Cloud SQL. GKE, Argo CD, Terraform and Kustomize. Datadog, Cloud Logging
  and OpenTelemetry. LLMs (OpenAI, Gemini) with LangGraph and the OpenAI
  Agents SDK ([LegalOn engineering](https://recruit.legalontech.jp/engineer/team/)).
  TokyoDev lists AI agent and search engineering roles
  ([TokyoDev](https://www.tokyodev.com/companies/legalon-technologies)).
  The overlap with the course is unusually close: gRPC and protobuf, Postgres
  with testcontainers, OpenTelemetry.
- **Prioritize.** [Drill 6](extra-drills.md#drill-6), Days
  [25](../course/day-25.md), [28](../course/day-28.md) and
  [41](../course/day-41.md).

---

## IT services and consulting {#it-services}

Services firms often hire for client projects, so the stack depends on the
client. Their interview processes aren't published, so plan for a
fundamentals screen as a default, not a known fact: the
[quick-fire fundamentals](rapid-fire.md) are built for it.

| Company | Locations | What the sources say | Go signal |
|---|---|---|---|
| Xoriant | Bengaluru, Pune, Chennai | A Silicon Valley-headquartered product engineering and technology services firm ([Xoriant careers](https://www.xoriant.com/careers/)). | **Unverified**: no Go listing confirmed. |
| Infosys | Bengaluru | A large IT services firm. Go developer listings were seen on Indeed India, but no primary source was checked. | **Unverified** |
| Aziro (formerly MSys Technologies) | Bengaluru, Pune | Product engineering services in storage, cloud and DevOps, renamed from MSys in 2025 ([Aziro press release](https://www.aziro.com/about-us/press-releases/aziro-s-year-of-transformation-a-year-of-evolution-partnerships-and-customer-value)). It acquired Gophers Lab to grow its fintech, API and cloud-native work ([Aziro press release](https://www.aziro.com/about-us/press-releases/msys-technologies-acquires-gophers-lab)). | **Unverified**: the listings weren't checked for Go specifics. |
| Zensar | Bengaluru, Hyderabad, Pune | Several Go listings: Go backend services, microservices, REST and gRPC APIs, distributed systems, messaging, observability, CI/CD, Kubernetes and Docker on AWS or Azure ([Built In](https://builtin.com/job/golang-developer/12116386)). Also a *Senior Golang Developer* role ([Built In](https://builtin.com/job/senior-golang-developer/12071874)). | Confirmed by listings. |
| MNJ Software | Remote (India) | IT services and outsourcing. A *Golang Developer with Docker and Kubernetes* listing appears on a third-party aggregator ([Jobright](https://jobright.ai/jobs/info/6a44068265e80d3c99f2b3ae)). | Listing details **Unverified**. |
| Xllent Corporate Services | Bengaluru | An outsourcing firm for finance, HR and legal services ([PitchBook](https://pitchbook.com/profiles/advisor/168857-02)). Possibly hiring on behalf of clients. | **Unverified** |
| Datamatics Technologies (KSA) | Riyadh, Jeddah, Dammam/Khobar | The Riyadh listings seen are mostly .NET. An example is a *Senior Backend Developer Tech Lead* role. It uses ASP.NET Core, SQL Server, Azure, Docker/Kubernetes, Redis and RabbitMQ, with integrations to Nafath and Tawakkalna ([Built In](https://builtin.com/job/senior-backend-developer-tech-lead/10888439)). | Go roles **Unverified**. |
| Farsighted Systems | Pune | A Pune-registered private company ([Economic Times profile](https://economictimes.indiatimes.com/company/farsighted-systems-private-limited/U72900PN2018PTC177473)). No public engineering information found. | **Unverified** |

- **Interview process for all eight: Unverified.**
- **Prioritize.** [Quick-fire fundamentals](rapid-fire.md), Days
  [1](../course/day-01.md), [4](../course/day-04.md),
  [7](../course/day-07.md) and [13](../course/day-13.md) for the screen, then
  Day [22](../course/day-22.md) and the [take-home playbook](take-home.md)
  for a practical round. For Zensar and MNJ Software add Day
  [41](../course/day-41.md) (containers, Kubernetes).

---

## Other SaaS and consumer {#other-saas}

### TECH CREW {#tech-crew}

Tokyo and remote · 4 listings on TokyoDev and Japan Dev.

- **Interview process: Unverified.**
- **Roles and stack.** Makes JinjiCREW, an HR and labour-management SaaS
  ([TokyoDev](https://www.tokyodev.com/companies/tech-crew)). Japan Dev's
  page, which Japan Dev marks as unverified, says Japanese communication
  skills are required ([Japan
  Dev](https://japan-dev.com/companies/tech-crew)). The *Software Engineer
  (Go / TypeScript / AI-Driven Development)* listing asks for business
  Japanese and is open to Japan residents only. It's fully remote, and runs
  on AWS
  ([TokyoDev](https://www.tokyodev.com/companies/tech-crew/jobs/software-engineer-go-typescript-ai-driven-development)).
- **Prioritize.** Check the language requirement first. Then Days
  [22](../course/day-22.md), [28](../course/day-28.md) and
  [32](../course/day-32.md), and the [take-home playbook](take-home.md).

### THECOO {#thecoo}

Tokyo · 2 listings on TokyoDev.

- **Interview process: Unverified.**
- **Roles and stack.** Runs Fanicon, a fan-community platform. The lead
  *Backend Engineer* role asks for five or more years of backend work, with
  Java, Node.js, Python or Go as examples. It also asks for microservices,
  Kubernetes and SQL performance, with business Japanese and English. JPY
  8–13M
  ([TokyoDev](https://www.tokyodev.com/companies/thecoo/jobs/backend-engineer)).
- **Prioritize.** Days [28](../course/day-28.md) (indexes, `EXPLAIN`),
  [32](../course/day-32.md), [35](../course/day-35.md) and
  [41](../course/day-41.md). [drill 3](extra-drills.md#drill-3) if live
  events or fan engagement come up.

### HungerStation {#hungerstation}

Riyadh · 2 listings on NaukriGulf. Part of Delivery Hero.

- **Interview process: Unverified.**
- **Roles and stack.** *Senior Backend Engineer*: Go, Ruby on Rails, Java or
  Python. PostgreSQL and NoSQL with normal forms, ACID, isolation levels,
  indexing and query optimization. Redis or Memcached. Grafana. DDD,
  microservices and migrating a monolith to microservices. Docker and
  Kubernetes on GCP. Event-driven architecture
  ([SmartRecruiters](https://jobs.smartrecruiters.com/DeliveryHero/744000094780935-senior-software-engineer)).
  Google Cloud's customer story says it runs on GKE
  ([Google Cloud](https://cloud.google.com/customers/hungerstation)).
- **Prioritize.** Day [28](../course/day-28.md) in depth: the ad names
  isolation levels and indexing. Then Days [32](../course/day-32.md) and
  [35](../course/day-35.md), and [drill 1](extra-drills.md#drill-1) reframed
  as an order and payment service.

---

## How to use this page {#how-to-use}

Pick the clusters that match your next three applications and drill these
hardest. Every cluster also gets the [walkthrough](walkthrough.md).

| Cluster | Days to drill hardest | Extra drills | Also |
|---|---|---|---|
| [Fintech, payments and trading](#fintech) | [25](../course/day-25.md), [28](../course/day-28.md), [32](../course/day-32.md), [35](../course/day-35.md) | [1](extra-drills.md#drill-1), [2](extra-drills.md#drill-2) | Ledger invariant and idempotency, out loud |
| [Kubernetes and platform](#kubernetes) | [16](../course/day-16.md), [25](../course/day-25.md), [38](../course/day-38.md), [41](../course/day-41.md) | [5](extra-drills.md#drill-5), [7](extra-drills.md#drill-7) | Read one cybozu-go operator |
| [Streaming, IoT and real-time](#streaming-iot) | [10](../course/day-10.md), [13](../course/day-13.md), [16](../course/day-16.md), [35](../course/day-35.md) | [3](extra-drills.md#drill-3), [4](extra-drills.md#drill-4) | [Take-home playbook](take-home.md) for Mujin |
| [Security and networking](#security) | [19](../course/day-19.md), [22](../course/day-22.md), [25](../course/day-25.md), [38](../course/day-38.md) | [7](extra-drills.md#drill-7) | [Take-home playbook](take-home.md) for HENNGE |
| [LLM and AI backends](#llm-ai) | [16](../course/day-16.md), [22](../course/day-22.md), [25](../course/day-25.md), [32](../course/day-32.md) | [6](extra-drills.md#drill-6) | [Pair-programming tips](take-home.md#pair-programming) for Recursive |
| [IT services and consulting](#it-services) | [1](../course/day-01.md), [4](../course/day-04.md), [7](../course/day-07.md), [13](../course/day-13.md) | none needed for the screen | [Quick-fire fundamentals](rapid-fire.md) |
| [Other SaaS and consumer](#other-saas) | [22](../course/day-22.md), [28](../course/day-28.md), [32](../course/day-32.md), [35](../course/day-35.md) | [1](extra-drills.md#drill-1), [3](extra-drills.md#drill-3) | Confirm language requirements first |
