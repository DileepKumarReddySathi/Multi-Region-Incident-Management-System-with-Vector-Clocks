# Multi-Region Incident Management System with Vector Clocks

A distributed incident management system that uses Vector Clocks to ensure causal ordering and detect conflicts across multiple geographic regions (US, EU, APAC).

## Features
- **Vector Clock Implementation**: Custom logic for causal consistency.
- **Multi-Region Architecture**: 3 independent services (Go) with 3 dedicated databases (PostgreSQL).
- **Asynchronous Replication**: Background workers propagate changes between regions.
- **Conflict Detection**: Automatically flags concurrent updates as conflicts.
- **Manual Resolution**: API endpoint to resolve conflicts and merge state.
- **Network Partition Simulation**: Scripted demonstration of system resilience.

## Architecture
- **Distributed Services**: 3 Go-based services representing US, EU, and APAC regions.
- **Persistence**: Dedicated PostgreSQL instance per region.
- **Consistency Model**: Eventual consistency using Vector Clocks for causal ordering.
- **Containerization**: Fully orchestrated with Docker Compose.

## Vector Clock Logic
The system implements logical clocks to track causality.
- **Increment**: Scale local counter on every write.
- **Compare**: Supports Before, After, Concurrent, and Equal relationships.
- **Merge**: Element-wise maximum to converge states.

## Replication Mechanism
- **Asynchronous**: Background workers periodically push local changes to peers.
- **Conflict Detection**: Occurs during replication when incoming data is causally concurrent with local data.
- **Idempotent**: Duplicate replication messages are safely ignored (detected via VC comparison).

## Conflict Resolution
- **Manual Intervention**: Conflicted incidents are flagged (`version_conflict=true`).
- **Resolve API**: User provides the intended state, the flag is cleared, and the local clock is incremented to mark the resolution event.

## Getting Started

### Prerequisites
- Docker and Docker Compose
- `curl` and `jq` (for simulation script)

### Installation
1. Clone the repository.
2. Run the system:
   ```bash
   docker-compose up --build
   ```

### API Endpoints
- `POST /incidents`: Create a new incident.
- `PUT /incidents/{id}`: Update an incident (requires vector clock).
- `GET /incidents`: List all incidents.
- `GET /incidents/{id}`: Get a specific incident.
- `POST /incidents/{id}/resolve`: Resolve a conflict.

## Simulation Script
To demonstrate conflict detection during a network partition, run:
```bash
chmod +x simulate_partition.sh
./simulate_partition.sh
```

## Environment Variables
See [.env.example](file:///.env.example) for the required environment variables.
