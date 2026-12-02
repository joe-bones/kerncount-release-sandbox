Shared contract fixtures for the in-app updater (spec "Contracts" + "Contract amendments").

Read by BOTH test suites, so the Go launcher and the Python GUI cannot drift apart silently:
- pytest: tests/test_update_contract.py
- go test: launcher/contract_test.go

`health.json` (started.json + /api/health) is run by tests/test_gui_update.py and launcher/health_contract_test.go.

Change a file here only together with both implementations.
