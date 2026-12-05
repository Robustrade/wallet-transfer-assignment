## Run locally

From the repository root, with Docker Compose v2 installed:

```bash
docker compose up --build -d api
docker compose logs -f api
```

When the API logs `listening`, open `docs/testing.http` and run the requests in order against `http://localhost:8080`.

## Run tests

```bash
docker compose --profile test run --build --rm tests
```