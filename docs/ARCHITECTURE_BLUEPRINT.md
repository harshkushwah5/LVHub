# Researcher Agent — Architecture Blueprint v2

This document maps **Architecture Blueprint v2** (single output path, two-stage Release Gate, independent append-only Log & Audit, and closed execution-feedback loop) to the `LVTrade-Research` codebase.

## Blueprint v2 Diagram

```mermaid
flowchart TD
    UP["User Portal (Chat • Tasks • Agent Status • Reports • Approvals)"]
    HM["Health Monitor (Manager • Agents • Gate • Core)"]
    LA["Log & Audit (Independent • Append-Only • Immutable)"]
    RM["Research Manager (Plan • Orchestrate • Synthesize • Decide • Checkpointed Tasks)"]
    RG["Release Gate (Gate 1: Data Quality + Gate 2: Human Approval)"]

    MTA["Market Trend Agent"]
    NSA["News & Sentiment Agent"]
    HDA["Historical Data Agent"]
    STA["Strategy Testing Agent"]
    RA["Risk Agent"]
    TAA["Trade Analysis Agent"]

    CORE["Shared Research Core (Data Sources • Models • Logs • Execution Feedback Store)"]
    BOT["LVTrade (External Bot: Independent Risk Checks • Execution • Positions)"]

    HM -->|Health Alerts| UP
    LA -->|Reports -> User Portal only| UP
    RM -->|Combined Research Summary| UP
    RM -->|Single Output Path: Recommendations| RG
    CORE -.->|Live Data-Quality Status| RG
    RG -->|Approved Recommendations| BOT
    BOT -->|Execution Feedback: fills, slippage, P&L, rejects| CORE

    RM --> MTA
    RM --> NSA
    RM --> HDA
    RM --> STA
    RM --> RA
    RM --> TAA

    MTA --> CORE
    NSA --> CORE
    HDA --> CORE
    STA --> CORE
    RA --> CORE
    TAA --> CORE
```

## Key Blueprint v2 Changes & Code Mapping

| Component | Implementation | Key v2 Behavior |
| :--- | :--- | :--- |
| **Research Manager** | `src/agents/research_manager.py` | **Coordinators removed**: directly orchestrates all 6 agents across Market Intelligence, Research & Testing, and Risk & Trades; supports checkpointed resumable tasks (`resume_task`); sole owner of outbound recommendations via `ReleaseGate`. |
| **Release Gate (NEW)** | `src/agents/release_gate.py` | Nothing reaches `LVTrade` unless both **Gate 1 (Data Quality: `< 5 min` freshness, completeness, source health)** and **Gate 2 (Human Approval in User Portal)** pass. Gate 1 failure drops to research-only. |
| **Log & Audit (CHANGED)** | `src/monitoring/audit_analyzer.py` | **Independent & append-only**: frozen `AuditLogEntry` records; reports exclusively to User Portal (`/api/v1/portal/audit`), never back into `ResearchManager`. |
| **Shared Research Core** | `src/core/shared_core.py` | Stores market/news/trade data plus live **Execution Feedback Store** (`fills`, `slippage`, `realized P&L`, `rejects`) and publishes `SharedCoreQualityStatus` enforced by `ReleaseGate`. |
| **Health Monitor** | `src/monitoring/health_monitor.py` | Continuous health checks across `ResearchManager`, 6 leaf agents, `ReleaseGate`, and `SharedResearchCore`. |
| **User Portal & LVTrade APIs** | `src/api/app.py` | Portal endpoints (`/api/v1/portal/{status,audit,audit/entries,reports,approvals}`) + task resume (`/api/v1/research/tasks/{task_id}/resume`) + external bot endpoints (`/api/v1/lvtrade/recommendations`, `/api/v1/lvtrade/feedback`). |
