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
cd web
npm ci; npm run build              # build the web front end (embedded into the binary)
cd ..\server
go run ./cmd/yawms dad -check      # test the MongoDB connection
go build -o bin/yawms.exe ./cmd/yawms
.\bin\yawms.exe dad                # run YaWMS: http://127.0.0.1:8080
.\bin\yawms.exe stop               # stop it (or Ctrl+C)
```
