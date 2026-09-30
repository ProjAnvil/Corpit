.PHONY: build build-go web test test-integration test-integration-provider test-e2e test-eval-harness lint init start stop restart status clean

BINARY := corpit
BUILD_DIR := bin

web:
	cd ./web && bun install && bun run build-only

build: web
	go build -o $(BUILD_DIR)/$(BINARY) ./cmd/corpit

build-go:
	go build -o $(BUILD_DIR)/$(BINARY) ./cmd/corpit

test:
	go test -v -race ./...

test-integration:
	go test -tags=integration -v ./tests/integration/

test-integration-provider:
	CORPIT_INTEGRATION_PROVIDER=1 go test -tags=integration -v ./tests/integration/

test-e2e:
	go test -tags=e2e -v -timeout 120s ./tests/e2e/

# 确定性（无 LLM/无 API key）评估自检，CI 可跑：
#   - TestScriptedOPCHarness:      ScriptedProvider 扮演理想 agent 跑 OPC
#     case 集，验证观测层/断言层/pass^k 打分本身正确；
#   - TestScriptedScenarioHarness: TC-S1 端到端 scenario——SeedCorpFromWizard
#     IT 公司模板 → HireAndBoot（role template）→ 授技能 → 设权限 → 建房
#     发指令 → agent 经真实 MCP 工具链调 corpit_run_python_script，由系统
#     python3 执行真实 hello_world.py（FakeUv 替身，无 uv/无网络）。
test-eval-harness:
	go test -tags=eval -run 'TestScripted(OPC|Scenario)Harness' ./tests/eval/ -v -timeout 600s

lint:
	go vet ./...

init: build
	$(BUILD_DIR)/$(BINARY) init -c configs/example.yaml

start: build
	$(BUILD_DIR)/$(BINARY) start -c configs/example.yaml

stop:
	$(BUILD_DIR)/$(BINARY) stop

restart: build
	$(BUILD_DIR)/$(BINARY) restart -c configs/example.yaml

status:
	$(BUILD_DIR)/$(BINARY) status -c configs/example.yaml

clean:
	rm -rf $(BUILD_DIR)
