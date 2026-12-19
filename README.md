# YaWMS
Yet Another WMS

## Documentation

- [Tech Stack](docs/TECH_STACK.md): technology decisions, dependency policy, open decisions
- [Process Model](docs/PROCESS_MODEL.md): Dad / Mum / Child runtime processes, supervision, job queue
- [Data Model](docs/DATA_MODEL.md): collections, validation, how Dad maintains the schema
- [Development Setup](docs/DEV_SETUP.md): prerequisites, `.env`, running the server, local MongoDB replica set

## Quick start

```powershell
Copy-Item .env.example .env        # then adjust .env
cd server
go run ./cmd/yawms dad -check      # test the MongoDB connection
```
