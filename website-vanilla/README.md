# Website

This site is built with plain HTML, CSS, and JavaScript. It is included in the default build and has no frontend package-manager dependencies.

The site calls Smee's `/api/v1` endpoints. To run it locally alongside another Smee instance, start a second process on a different port with alert processing disabled so it does not start a second event consumer:

```sh
go run ./cmd/alertmanager \
  --port 8081 \
  --web-root ./website-vanilla \
  --disable-alert-manager \
  --postgres-url 'postgres://USER:PASSWORD@HOST:5432/DB?sslmode=disable' \
  --opa-url 'https://OPA' \
  --client-id 'CLIENT_ID' \
  --client-secret 'CLIENT_SECRET' \
  --couch-address 'http://COUCHDB:5984' \
  --couch-username 'USERNAME' \
  --couch-password 'PASSWORD'
```

Open `http://localhost:8081/dashboard`. Add the usual command-server flags if you want to use the AV command page; Redis and the event hub are not used by this preview process.

The vanilla site is included in the default `make build`, `make docker`, and `make deploy` workflows. It preserves the navigation, dashboard, room details, maintenance and status actions, incident actions, and AV command forms.
