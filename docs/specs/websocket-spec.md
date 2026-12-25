# SFPanel WebSocket 스펙

> WebSocket 라우트 확인: 2026-09-25 · 기준 버전: v0.78.0 (`router.go`에 등록된 WS 8개 전부 수록)
>
> WebSocket 8개(번호 섹션 §1–§7 + `1b. /ws/cluster/overview`) + SSE 스트리밍. SSE 섹션은 문서 하단 참조.
>
> `/ws/ai/attach`(§7)는 tmux 세션 연결이며, 인증은 단발성 ws-ticket(`?ticket=`, 60초)이 기본이고 레거시 `?token=`은 루프백에서만 허용된다.
>
> v0.10.0 이후 추가된 SSE 엔드포인트(예: `/system/update`, `/appstore/.../install`, `/compose/.../up-stream`, `/compose/.../update-stream`)는 본 문서에 부분적으로만 반영되어 있습니다. 권한 있는 출처는 `internal/api/router.go` + `internal/api/middleware/proxy.go`(스트리밍 엔드포인트 화이트리스트). 변경 요약은 `CHANGELOG.md`를 참조하세요.

## 개요

### 라이브러리
- **백엔드**: `gorilla/websocket` (Go)
- **프론트엔드**: 네이티브 `WebSocket` API (브라우저)
- **터미널 렌더링**: `@xterm/xterm` (컨테이너 로그, 컨테이너 셸, 시스템 터미널)

### 인증 방식

모든 WebSocket 엔드포인트는 **쿼리 파라미터** 방식으로 JWT 토큰을 전달한다.

```
ws://host/ws/metrics?token=<JWT>
```

- WebSocket 프로토콜은 HTTP 핸드셰이크 시 커스텀 헤더 전송이 제한적이므로, `Authorization` 헤더 대신 `token` 쿼리 파라미터를 사용한다.
- JWT는 HS256 알고리즘으로 서명되며, `username`과 `exp`(만료시간) 클레임을 포함한다.
- 토큰 검증 실패 시 WebSocket 업그레이드 전에 HTTP 401 응답을 반환한다.

**인증 실패 응답** (업그레이드 전 HTTP):
```json
{"error": "missing token"}
```
```json
{"error": "invalid or expired token"}
```

### Origin 검사

서버측 `websocket.Upgrader`의 `CheckOrigin`은 모든 origin을 허용한다 (`return true`).

### 프론트엔드 토큰 획득

`api.getToken()` 메서드로 `localStorage`에 저장된 JWT 토큰을 조회하여 쿼리 파라미터에 포함한다.

### 프로토콜 자동 감지

프론트엔드에서 현재 페이지 프로토콜에 따라 `ws:` / `wss:`를 자동으로 결정한다:

```typescript
const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
const wsUrl = `${protocol}//${window.location.host}/ws/...?token=${token}`
```

---

## 엔드포인트

### 1. `/ws/metrics` -- 실시간 시스템 메트릭

| 항목 | 값 |
|------|-----|
| **용도** | 대시보드 실시간 시스템 리소스 모니터링 |
| **인증** | `?token=<JWT>` (필수) |
| **통신 방향** | 서버 -> 클라이언트 (단방향 푸시) |
| **전송 주기** | **2초** (`time.NewTicker(2 * time.Second)`) |
| **메시지 타입** | JSON (TextMessage) |
| **사용 페이지** | `Dashboard.tsx` |
| **라우트 등록** | `e.GET("/ws/metrics", ...)` (인증 미들웨어 바깥, 토큰은 쿼리 파라미터로 자체 검증) |
| **Docker 의존성** | 없음 (항상 등록) |

**메시지 형식 (서버 -> 클라이언트):**

```json
{
  "cpu": 23.5,
  "mem_total": 8589934592,
  "mem_used": 4294967296,
  "mem_percent": 50.0,
  "swap_total": 2147483648,
  "swap_used": 536870912,
  "swap_percent": 25.0,
  "disk_total": 107374182400,
  "disk_used": 53687091200,
  "disk_percent": 50.0,
  "net_bytes_sent": 123456789,
  "net_bytes_recv": 987654321,
  "timestamp": 1740500000000
}
```

**데이터 필드 설명:**

| 필드 | 타입 | 설명 |
|------|------|------|
| `cpu` | `float64` | CPU 사용률 (%) -- 전체 CPU 평균, 1초 샘플링 |
| `mem_total` | `uint64` | 전체 물리 메모리 (bytes) |
| `mem_used` | `uint64` | 사용 중 메모리 (bytes) |
| `mem_percent` | `float64` | 메모리 사용률 (%) |
| `swap_total` | `uint64` | 전체 스왑 (bytes) |
| `swap_used` | `uint64` | 사용 중 스왑 (bytes) |
| `swap_percent` | `float64` | 스왑 사용률 (%) |
| `disk_total` | `uint64` | 루트(`/`) 파티션 전체 크기 (bytes) |
| `disk_used` | `uint64` | 루트 파티션 사용량 (bytes) |
| `disk_percent` | `float64` | 디스크 사용률 (%) |
| `net_bytes_sent` | `uint64` | 부팅 이후 누적 송신 바이트 |
| `net_bytes_recv` | `uint64` | 부팅 이후 누적 수신 바이트 |
| `timestamp` | `int64` | Unix 밀리초 타임스탬프 |

**서버 구현 세부사항:**

- `monitor.GetMetrics()` 호출 시 CPU 측정에 1초(`cpu.Percent(1*time.Second, false)`)가 소요된다.
- 따라서 실제 전송 간격은 약 3초이다 (2초 ticker + 1초 CPU 샘플링).
- 메트릭 수집 에러 발생 시 해당 틱은 건너뛴다 (`continue`).
- 클라이언트 연결 해제 감지를 위한 별도 고루틴이 `ReadMessage()`를 루프한다.

**프론트엔드 처리:**

- `useWebSocket` 훅을 통해 연결하며, 자동 재연결이 활성화되어 있다.
- 수신된 메트릭을 파싱하여 실시간 카드(CPU, 메모리, 디스크, 네트워크) 업데이트 및 차트 데이터를 누적한다.
- 네트워크 전송률은 이전 메트릭과의 누적 바이트 차이를 시간차로 나누어 계산한다.
- 차트 데이터는 최대 2880개 포인트(24시간 기준, 30초 간격)로 제한된다.

---

### 1b. `/ws/cluster/overview` -- 클러스터 개요 실시간 푸시

| 항목 | 값 |
|------|-----|
| **용도** | 클러스터 대시보드(상태+개요+최근 이벤트) 실시간 갱신 |
| **인증** | `?token=<JWT>` (필수) |
| **통신 방향** | 서버 -> 클라이언트 (단방향 푸시) |
| **전송 주기** | **5초** (`overviewBroadcastInterval`) |
| **메시지 타입** | JSON (TextMessage) |
| **사용 페이지** | `cluster/ClusterNodes.tsx` |
| **라우트 등록** | `e.GET("/ws/cluster/overview", featureWS.ClusterOverviewWS(...))` |

기존 15초 HTTP 3중 폴링(`/cluster/status` + `/cluster/overview` + `/cluster/events`)을 대체한다. 노드별 **단일 공유 샘플러**(`internal/feature/websocket/cluster_overview.go`)가 스냅샷을 만들어 그 노드의 모든 대시보드 연결에 fan-out한다. 리더는 로컬 Raft FSM + 이벤트 버스에서 만들고, 팔로워는 틱마다 리더의 `GET /cluster/overview`를 한 번 받아 그 개요를 싣는다(v0.79.4+, 노드 상태는 리더만 듣는 하트비트에서 온다). 리더에 닿지 않을 때만 팔로워 자신의 FSM 뷰를 `stale=true`로 보낸다: 누가 클러스터에 있는지는 맞지만 서버의 상태는 리더만 안다. 프론트는 `leader_id`가 비어 있으면(리더 없음) 그 목록을 상태 "알 수 없음"으로 그리고, 리더가 있으면 마지막으로 받은 목록을 둔다. 최근 기록(`events`)도 리더의 것이다. `latest_version`은 리더의 업데이트 확인기가 마지막으로 본 릴리스로, 리더의 스냅샷과 리더 개요를 옮긴 팔로워의 스냅샷에만 있다(확인기가 아직 못 봤으면 없음). 메시지 형식:

```json
{
  "enabled": true, "local_id": "<uuid>", "is_leader": true, "stale": false,
  "name": "svrforum", "node_count": 2, "leader_id": "<uuid>", "latest_version": "0.80.0",
  "nodes": [ /* ClusterNode[] */ ], "metrics": [ /* ClusterNodeMetrics[] */ ],
  "events": [ /* 최근 20개 ClusterEvent */ ]
}
```

클러스터 비활성 노드에서는 `{"enabled": false}`만 푸시되며 프론트는 이를 무시한다. 프론트는 첫 페인트를 위해 마운트 시 1회 HTTP fetch를 유지하고, 이후 라이브 갱신은 WS로 받는다. 12초 동안 스냅샷이 없으면(소켓을 막는 프록시) 15초마다 `GET /cluster/overview`를 읽는다.

---

### 2. `/ws/logs` -- 시스템 로그 실시간 스트리밍

| 항목 | 값 |
|------|-----|
| **용도** | 시스템 로그 파일의 실시간 `tail -n 0 -F` 스트리밍 (연결 뒤에 쓰인 줄만) |
| **인증** | `?token=<JWT>` (필수) |
| **쿼리 파라미터** | `source` (필수): 로그 소스 키 |
| **통신 방향** | 서버 -> 클라이언트 (단방향 푸시) |
| **메시지 타입** | 텍스트 (TextMessage) -- 한 줄씩 |
| **사용 페이지** | `Logs.tsx` |
| **라우트 등록** | `e.GET("/ws/logs", ...)` (인증 미들웨어 바깥) |
| **Docker 의존성** | 없음 (항상 등록) |

**쿼리 파라미터:**

| 파라미터 | 필수 | 설명 |
|----------|------|------|
| `token` | 예 | JWT 토큰 |
| `source` | 예 | 로그 소스 식별자 (아래 허용 목록 참조) |

**허용된 로그 소스 (`source` 값):**

| source 키 | 이름 | 파일 경로 |
|-----------|------|-----------|
| `syslog` | System Log | `/var/log/syslog` |
| `auth` | Auth Log | `/var/log/auth.log` |
| `kern` | Kernel Log | `/var/log/kern.log` |
| `nginx-access` | Nginx Access | `/var/log/nginx/access.log` |
| `nginx-error` | Nginx Error | `/var/log/nginx/error.log` |
| `sfpanel` | SFPanel | `/var/log/sfpanel.log` |
| `dpkg` | Package Manager | `/var/log/dpkg.log` |
| `ufw` | Firewall (UFW) | `/var/log/ufw.log` |

**메시지 형식 (서버 -> 클라이언트):**

```
Mar 15 10:23:45 server sshd[12345]: Accepted publickey for admin from 192.168.1.1
```

- 각 메시지는 로그 파일의 한 줄이다 (줄바꿈 없이 `scanner.Bytes()` 그대로 전송).
- JSON이 아닌 **평문 텍스트**로 전송된다.

**에러 처리 (업그레이드 전):**

| 상황 | HTTP 코드 | 응답 |
|------|-----------|------|
| `source` 파라미터 누락 | 400 | `"missing source parameter"` |
| 알 수 없는 source 키 | 400 | `"unknown log source: {key}"` |
| 로그 파일 미존재 | 404 | `"log file does not exist: {path}"` |

**에러 처리 (업그레이드 후):**

- `tail -f` 시작 실패 시 에러 메시지를 WebSocket TextMessage로 전송 후 연결 종료.

**서버 구현 세부사항:**

- `tail -f <path>` 프로세스를 생성하여 stdout을 WebSocket으로 스트리밍한다.
- 핸들러 종료 시 `cmd.Process.Kill()`로 tail 프로세스를 정리한다.
- 클라이언트 연결 해제 감지를 위한 별도 고루틴이 `ReadMessage()`를 루프한다.

**프론트엔드 처리:**

- `Logs.tsx`에서 직접 WebSocket을 생성/관리한다 (`useWebSocket` 훅 미사용).
- 수신 메시지를 먼저 JSON 파싱 시도 (`{line: string}` 또는 `{lines: string[]}` 형식)하고, 실패 시 평문 텍스트로 처리한다.
- "Live" 버튼 토글로 스트리밍 시작/중지를 제어한다.
- 자동 재연결은 없다 (수동 Live 토글 방식).

---

### 3. `/ws/docker/containers/:id/logs` -- 컨테이너 로그 스트리밍

| 항목 | 값 |
|------|-----|
| **용도** | 특정 Docker 컨테이너의 로그 실시간 스트리밍 |
| **인증** | `?token=<JWT>` (필수) |
| **경로 파라미터** | `:id` -- Docker 컨테이너 ID 또는 이름 |
| **통신 방향** | 서버 -> 클라이언트 (단방향 푸시) |
| **메시지 타입** | 텍스트 (TextMessage) -- 줄 단위, 끝에 `\n` 포함 |
| **사용 컴포넌트** | `ContainerLogs.tsx` |
| **라우트 등록** | `e.GET("/ws/docker/containers/:id/logs", ...)` (Docker 가용 시에만 등록) |
| **Docker 의존성** | 필수 (`dockerClient != nil` 조건) |

**쿼리 파라미터:**

| 파라미터 | 필수 | 설명 |
|----------|------|------|
| `token` | 예 | JWT 토큰 |

**메시지 형식 (서버 -> 클라이언트):**

```
2026-02-25T10:23:45.123456Z stdout: Starting server on port 8080\n
```

- Docker SDK의 `ContainerLogs` API로 스트림을 받아 줄 단위로 전송한다.
- Docker 멀티플렉스 로그 프레임의 8바이트 헤더를 자동 제거한다 (stdout=0x01, stderr=0x02).
- 각 메시지 끝에 `\n`을 추가하여 터미널 줄바꿈을 보장한다.
- `tail: "100"` 옵션으로 최근 100줄부터 시작하여 실시간 follow 한다.

**서버측 Docker API 호출 옵션:**

```go
container.LogsOptions{
    ShowStdout: true,
    ShowStderr: true,
    Follow:     true,
    Tail:       "100",
}
```

**에러 처리:**

- 컨테이너 로그 스트림 획득 실패 시: `"error: {메시지}"` 텍스트 메시지 전송 후 연결 종료.

**프론트엔드 처리:**

- `ContainerLogs.tsx`에서 직접 WebSocket을 생성한다 (`useWebSocket` 훅 미사용).
- xterm.js Terminal에 `disableStdin: true`, `convertEol: true` 옵션으로 읽기 전용 표시.
- 로그 라인을 `logLinesRef`에 누적하여 다운로드 기능 지원.
- 자동 재연결은 없다 (컴포넌트 마운트 시 1회 연결, 언마운트 시 종료).

---

### 4. `/ws/docker/containers/:id/exec` -- 컨테이너 인터랙티브 셸

| 항목 | 값 |
|------|-----|
| **용도** | Docker 컨테이너 내 인터랙티브 셸 (`/bin/sh`) 접속 |
| **인증** | `?token=<JWT>` (필수) |
| **경로 파라미터** | `:id` -- Docker 컨테이너 ID 또는 이름 |
| **통신 방향** | 양방향 (클라이언트 <-> 서버) |
| **메시지 타입** | 텍스트 (TextMessage) |
| **사용 컴포넌트** | `ContainerShell.tsx` |
| **라우트 등록** | `e.GET("/ws/docker/containers/:id/exec", ...)` (Docker 가용 시에만 등록) |
| **Docker 의존성** | 필수 (`dockerClient != nil` 조건) |

**쿼리 파라미터:**

| 파라미터 | 필수 | 설명 |
|----------|------|------|
| `token` | 예 | JWT 토큰 |

**메시지 형식:**

**서버 -> 클라이언트 (셸 출력):**
- 타입: `TextMessage`
- 내용: 셸 프로세스의 stdout/stderr raw 바이트 (최대 4096바이트 청크)

**클라이언트 -> 서버 (키보드 입력):**
- 타입: `TextMessage`
- 내용: xterm.js `onData` 이벤트에서 발생한 문자열 (키 입력, 제어 문자 포함)

**클라이언트 -> 서버 (터미널 리사이즈):**
```json
{
  "type": "resize",
  "cols": 120,
  "rows": 40
}
```

**리사이즈 메시지 처리:**

서버에서 수신 메시지를 JSON 파싱 시도하여 `type: "resize"` 여부를 확인하고, 해당하면 Docker `ExecResize` API로 TTY 크기를 조정한다. 일반 텍스트 입력은 exec stdin에 직접 전달한다.

**Docker Exec 설정:**

```go
container.ExecOptions{
    Cmd:          []string{"/bin/sh"},
    AttachStdin:  true,
    AttachStdout: true,
    AttachStderr: true,
    Tty:          true,
}
```

**에러 처리:**

- exec 생성 실패 시: `"error: {메시지}"` 텍스트 메시지 전송 후 연결 종료.

**프론트엔드 처리:**

- `ContainerShell.tsx`에서 직접 WebSocket을 생성한다.
- xterm.js Terminal에 `cursorBlink: true`, `convertEol: true` 옵션.
- `term.onData()` -- 키 입력을 WebSocket으로 전송.
- `term.onResize()` -- 터미널 크기 변경 시 resize JSON 메시지 전송.
- URL 자동 감지·클릭은 자체 링크 provider(`lib/terminalLinks.ts`): 화면이 줄바꿈한 행과, 프로그램(Claude Code 등)이 직접 줄을 끊은 긴 URL도 하나로 잇는다.
- 자동 재연결은 없다.

---

### 5. `/ws/terminal` -- 시스템 터미널 (PTY)

| 항목 | 값 |
|------|-----|
| **용도** | 호스트 서버의 인터랙티브 셸 접속 (PTY 기반) |
| **인증** | `?token=<JWT>` (필수) |
| **통신 방향** | 양방향 (클라이언트 <-> 서버) |
| **메시지 타입** | Binary (BinaryMessage) -- 서버->클라, 입력 데이터도 Binary 가능 |
| **사용 페이지** | `Terminal.tsx` |
| **라우트 등록** | `e.GET("/ws/terminal", ...)` (인증 미들웨어 바깥) |
| **Docker 의존성** | 없음 (항상 등록) |

**쿼리 파라미터:**

| 파라미터 | 필수 | 설명 |
|----------|------|------|
| `token` | 예 | JWT 토큰 |
| `session_id` | 아니오 | 세션 식별자 (기본값: `"default"`) |

**세션 관리:**

시스템 터미널은 **영속적 세션(persistent session)** 을 지원한다:

- `session_id`가 동일하면 기존 PTY 세션에 재접속한다.
- 재접속 시 **스크롤백 버퍼**(256KB 링 버퍼)에 저장된 이전 출력이 먼저 전송된다.
- 세션당 하나의 PTY 프로세스가 유지되며, 여러 WebSocket 클라이언트가 동시 접속 가능하다 (fan-out 브로드캐스트).
- 프로세스 종료 감지: `cmd.ProcessState != nil`이면 세션을 폐기하고 새로 생성한다.

**세션 타임아웃:**

- `CleanupTerminalSessions` 고루틴이 1분마다 유휴 세션을 검사한다.
- 타임아웃 값은 DB `settings` 테이블의 `terminal_timeout` 키에서 읽는다 (분 단위, 기본 30분).
- `terminal_timeout = 0`이면 자동 만료 없음.

**셸 선택:**

서버에서 `/bin/bash` -> `/bin/sh` 순서로 존재하는 셸을 자동 선택한다. 환경 변수:
- `TERM=xterm-256color`
- `LANG=en_US.UTF-8`

**메시지 형식:**

**서버 -> 클라이언트 (셸 출력):**
- 타입: `BinaryMessage`
- 내용: PTY stdout raw 바이트 (최대 4096바이트 청크)
- 동시에 스크롤백 버퍼에도 기록된다.

**클라이언트 -> 서버 (키보드 입력):**
- 타입: `BinaryMessage` (프론트엔드에서 `TextEncoder.encode(data)`로 변환)
- 내용: 키 입력 바이트

**클라이언트 -> 서버 (터미널 리사이즈):**
- 타입: `TextMessage`
- 내용:
```json
{
  "type": "resize",
  "cols": 120,
  "rows": 40
}
```

**리사이즈 메시지 처리:**

서버는 메시지 타입이 `TextMessage`인 경우에만 JSON 파싱을 시도한다. `type: "resize"`이면 `pty.Setsize()`로 PTY 윈도우 크기를 조정한다. 그 외의 경우 PTY stdin에 직접 전달한다.

**에러 처리:**

- PTY 시작 실패 시: `"Failed to start shell: {메시지}"` 텍스트 메시지 전송 후 연결 종료.

**프론트엔드 처리:**

- `Terminal.tsx`의 `TerminalSession` 컴포넌트에서 직접 WebSocket을 생성한다.
- `ws.binaryType = 'arraybuffer'`로 설정하여 바이너리 데이터를 `ArrayBuffer`로 수신.
- `onmessage`에서 `ArrayBuffer`이면 `Uint8Array`로 변환하여 xterm.js에 쓴다.
- 키 입력은 `TextEncoder.encode(data)`로 바이너리 전송한다.
- 연결 직후 초기 resize 메시지를 전송하여 서버측 PTY 크기를 동기화한다.
- 탭 관리: 복수 탭 지원, `localStorage`에 탭 목록 및 활성 탭 저장.
- 폰트 크기 조절 (10~24px, 기본 14px), 검색(SearchAddon), 링크 감지(자체 provider, 끊어진 URL도 하나로).
- 자동 재연결은 없다 (세션 영속성으로 수동 재접속 시 이전 출력 복원).

---

### 6. `/ws/docker/compose/:project/logs` -- Compose 프로젝트 로그 스트리밍

| 항목 | 값 |
|------|-----|
| **용도** | Docker Compose 프로젝트의 서비스 로그 실시간 스트리밍 |
| **인증** | `?token=<JWT>` (필수) |
| **경로 파라미터** | `:project` -- Compose 프로젝트명 |
| **통신 방향** | 서버 -> 클라이언트 (단방향 푸시) |
| **메시지 타입** | 텍스트 (TextMessage) -- 줄 단위, 끝에 `\n` 포함 |
| **라우트 등록** | `e.GET("/ws/docker/compose/:project/logs", ...)` (Docker 가용 시에만 등록) |
| **Docker 의존성** | 필수 (`dockerClient != nil` 조건) |

**쿼리 파라미터:**

| 파라미터 | 필수 | 설명 |
|----------|------|------|
| `token` | 예 | JWT 토큰 |
| `tail` | 아니오 | 초기 표시 줄 수 (기본값: `100`) |
| `service` | 아니오 | 특정 서비스명 필터 (미지정 시 모든 서비스) |

**메시지 형식 (서버 -> 클라이언트):**

```
nginx-1  | 2026-04-10 10:23:45 [notice] worker process started\n
redis-1  | 1:M 10 Apr 2026 10:23:46.123 * Ready to accept connections\n
```

- ComposeManager의 `StreamLogs(ctx, project, tail, service, callback)`를 호출하여 스트림을 받아 줄 단위로 전송한다.
- 각 메시지 끝에 `\n`을 추가하여 줄바꿈을 보장한다.
- `service` 파라미터 지정 시 해당 서비스의 로그만 스트리밍한다.

**에러 처리:**

- 로그 스트림 실패 시: `"error: {메시지}\n"` 텍스트 메시지 전송 후 연결 종료.

**서버 구현 세부사항:**

- `safeWSWriter`를 사용하여 동시 쓰기를 직렬화한다.
- 별도 고루틴에서 `StreamLogs`를 실행하며, 클라이언트 연결 해제 시 컨텍스트 취소로 스트림을 정리한다.
- 클라이언트 연결 해제 감지를 위한 별도 고루틴이 `ReadMessage()`를 루프한다.

---

### 7. `/ws/ai/attach` -- AI 세션 접속 (tmux 클라이언트)

| 항목 | 값 |
|------|-----|
| **용도** | 패널이 관리하는 tmux 세션(Claude/Codex/Gemini/셸)에 브라우저를 붙인다 |
| **인증** | `?ticket=` (또는 루프백 한정 `?token=`) — `/ws/terminal`과 동일한 `auth.AuthenticateWSUpgrade` |
| **통신 방향** | 양방향 |
| **메시지 타입** | Binary (출력·입력, 터치 스크롤의 표시+휠 보고 포함), Text (`{"type":"resize"}`, `{"type":"latest"}`, `{"type":"visible"}` 및 안내 문구) |
| **사용 페이지** | `Terminal.tsx` (`SessionPane` → `TerminalSession wsPath="/ws/ai/attach"`) |
| **라우트 등록** | `e.GET("/ws/ai/attach", cluster.WrapEchoWSHandler(...))` |

**쿼리 파라미터:** `session_id` (필수, 12자리 hex — 표의 id).

**계정:** 행의 `run_as`. 행이 없는 세션(목록의 `unknown`)은 목록이 그 세션을 찾은 소켓의 계정이다 — 패널 계정이 아니다. 어느 소켓에도 없으면 1번에서 끝난다.

**동작 순서:**

1. 세션이 없으면 Text `[session ended]` 한 프레임 후 종료 (클라이언트 없이).
2. `tmux capture-pane -p -e -J -S -2000 -E -1` 결과를 CR LF로 바꿔 Binary 한 프레임으로 먼저 보낸다 — 화면 위의 이력이 xterm 스크롤백에 먼저 채워진다.
3. PTY에서 `[runuser -u <계정> --] tmux -f /dev/null -S /run/sfpanel/ai/<uid>/sfpanel set-option -t <id> mouse on ; <터치 스크롤 바인딩> ; attach-session -t <id>`를 띄운다 — 예전 패널이 띄운 tmux 서버도 붙을 때마다 휠 보고와 터치 스크롤을 갖추고, 바인딩을 거부하는 서버에는 붙지 않는다(한 명령 줄). 이후는 `/ws/terminal`과 같은 루프 (resize → `pty.Setsize`, 0×0 무시, 30초 ping / 70초 read deadline).
4. 소켓이 닫히면 클라이언트만 죽고(SIGHUP) 세션은 그대로다. 클라이언트가 먼저 끝나면(다른 곳에서 kill) Text `[detached]` 후 소켓을 닫는다.

**터치 스크롤:** `GET /api/v1/ai/tools`의 `touch_scroll`이 `true`면 페이지는 손가락이 지난 줄마다 SGR 휠 보고 두 개를 붙여 Binary로 보낸다 — Shift를 누른 휠(`ESC [<68;열;행M` 위로 / `69` 아래로) 다음에 평범한 휠(`64` / `65`). attach가 묶은 바인딩(`touchScrollCommands`, `internal/feature/ai/testdata/touch_scroll_bindings.json`)에서, 복사 모드이거나 휠을 직접 받는 프로그램이 없는 패인이면 Shift 휠이 복사 모드를 한 줄 움직이고(처음이면 `copy-mode -e`로 들어가며 한 줄) 뒤의 평범한 휠은 패인만 고르는 테이블에서 소비된다. 휠을 직접 받는 프로그램(alternate screen 또는 마우스 모드, 예: Codex)이면 Shift 휠은 아무 일도 하지 않고 평범한 휠이 마우스에서 온 것처럼 넘어간다 — 한 줄에 보고 하나, 얼마나 움직일지는 프로그램이 정한다(Codex 한 행, vim 세 줄). 데스크톱 xterm.js는 Shift 휠을 보내지 않으므로 마우스 휠은 tmux 기본 그대로(복사 모드 5줄)다. 키가 아니라 마우스 이벤트인 이유: tmux는 빠르게 몰려 온 키를 붙여넣기로 보고 바인딩을 건너뛰는데 드래그의 쌍은 몰려서 온다. 그 감지를 끄면(`assume-paste-time 0`) 복사 모드로 올려 둔 패인에 붙여넣은 글이 복사 모드 바인딩을 거쳐(Space가 페이지를 내리다 맨 아래에서 빠져나감) 나머지가 셸에서 실행됐다. 쌍은 항상 한 번에 보낸다: Shift 휠 뒤의 키가 그 테이블에 없으면 tmux가 그 키를 버린다.

**기록 보기:** `touch_history`도 `true`면 기록 쪽으로 끄는 손가락은 위의 쌍 대신 페이지가 직접 스크롤하는 사본으로 간다 — `GET /api/v1/ai/sessions/:id/scrollback`의 사본을 읽기 전용 xterm으로 라이브 화면 위에 정확히 겹쳐 열고, 픽셀 단위로 움직인다(관성 포함). 이 동안 WebSocket에는 아무것도 보내지 않는다. pane이 대체 화면·복사 모드이거나 크기가 페이지와 다르면 사본이 없으므로 그 몸짓은 위의 쌍으로 간다. 맨 아래로 돌아오거나, 탭·입력(키보드, 키 막대·앱이 `__wsRef`로 보내는 키, 붙여넣기)·크기 변경·연결 끊김·↓ 버튼이 있으면 사본을 닫고 라이브 화면으로 돌아간다 — 입력은 라이브 화면을 위한 것이다.

**최신 출력:** `GET /api/v1/ai/tools`의 `attach_latest`가 `true`면 페이지는 최신 출력으로 돌아갈 때 — 터미널 위의 ↓ 버튼, 작성창의 보내기(복사 모드에서는 글이 그 모드의 키가 된다), Android 앱의 "맨 아래로"(터미널의 `scrollLines`를 버퍼 길이만큼 부른다) — Text 프레임 `{"type":"latest"}`를 보낸다. 서버는 tmux 명령 하나(`if-shell -F -t <id> '#{pane_in_mode}' 'send-keys -X -t <id> cancel'`)로 pane이 복사 모드일 때만 거기서 나오게 한다 — tmux를 거쳐 뒤로 스크롤한 pane은 복사 모드에 있고, 대체 화면만 가진 xterm에는 움직일 것이 없다. 복사 모드가 아닌 pane에는 아무것도 보내지 않는다(무조건 보내는 `q`·Esc는 프로그램의 키가 된다). HTTP 라우트가 아닌 이유는 스크롤 버튼을 누를 때마다 감사 로그 행이 생기기 때문이다. 키보드가 열리며 생기는 크기 변경은 이 프레임을 보내지 않는다. 검색이 사본을 요청했는데 pane이 복사 모드면 같은 프레임을 보내고 다시 요청한다.

**보고 있음:** `GET /api/v1/ai/tools`의 `attach_visible`이 `true`면 페이지는 누군가 이 세션을 보고 있는지를 Text 프레임 `{"type":"visible","on":true}` / `{"type":"visible","on":false}`로 알린다. 보고 있는 동안 20초마다 다시 보내고, 60초 동안 없으면 서버는 끝난 것으로 본다 — 얼어붙은 폰의 페이지도 ping에는 답한다. 소켓이 끝나면 `false`와 같다(페이지는 다른 세션으로 옮길 때 소켓을 닫을 뿐이다). 붙은 것만으로는 본 것이 아니다: 가려진 탭도 스스로 다시 붙는다. 누가 보고 있는지는 패널의 메모리에 있고, `GET /ai/sessions`의 `seen`은 그것으로 답한다. 세션의 tmux 옵션 `@sfpanel_seen`에는 패널이 다시 시작해도 알아야 하는 것만 적는다: 보기 시작할 때, 마지막 페이지의 보기가 끝날 때(말없이 끝난 것은 다음에 읽을 때 그 페이지의 마지막 말의 시각으로), 보는 동안 세션이 새로 기다리게 되었을 때. 20초마다 오는 프레임으로는 적지 않는다 — tmux는 옵션을 적을 때마다 그 계정에 붙은 모든 화면을 다시 그리므로, 가만히 열어 둔 페이지가 몇 KB씩 받고 화면 낭독기가 처음부터 다시 읽었다. tmux 호출은 읽기 루프 밖에서 하므로 타자를 막지 않는다. HTTP 라우트가 아닌 이유는 최신 출력과 같다.

**친 키:** 페이지가 보내는 입력에서 서버는 사람이 마지막으로 키를 친 때를 센다. 승인과 질문, 벨에 답했는지를 이것으로 안다(api-spec § `GET /ai/sessions`). 터미널이 스스로 보내는 것은 키가 아니다: 마우스 보고(`ESC [<…M`·`m`, 터치 스크롤 포함), 포커스(`ESC [I`·`ESC [O`), 붙을 때 tmux가 묻는 것에 대한 답(`ESC [?…c`·`ESC [>…c`·`ESC […R`·`ESC […n`·`ESC […t`·`ESC P…`·`ESC ]…`). 한 프레임이 이것들뿐이면 친 것이 없다. 방향키와 Esc는 친 것이다. 왼쪽 버튼을 같은 자리에서 눌렀다 뗀 것(폰의 탭)도, 창의 프로그램이 마우스를 받을 때만, 친 것으로 센다: Claude Code의 전체 화면은 `1. Yes`를 눌러 고를 수 있다. 무엇을 쳤는지는 어디에도 남기지 않는다. tmux에 물어보는 것은 답이 될 수 있는 키면 바로, 1초에 한 번까지다: Enter·Esc·방향키, 그리고 홀로 친 숫자나 글자(`1`, `y`). 앞 글자에 1초 안에 이어 친 것은 글이고, 글은 10초에 한 번까지다: 한 번 물을 때마다 프로세스가 몇 개 뜨고, 패널 계정이 아니면 `runuser`가 로그인 기록(`auth.log`)에 두 줄을 남긴다.

**검색:** tmux 세션에서 xterm이 가진 것은 화면 한 장뿐이라(대체 화면), 검색은 위 기록 보기의 사본에서 찾는다 — 사본을 라이브 화면 위에 열고 일치하는 줄을 가운데로 가져온다. WebSocket에는 아무것도 보내지 않는다. 사본이 없으면(대체 화면 프로그램, `touch_history` 없는 패널) 보이는 화면에서만 찾고 페이지가 그렇게 표시한다.

**세션 유지:** 서버 측 세션 객체나 스크롤백 링버퍼는 없다 — tmux가 세션이다. 페이지는 활성 탭 하나에만 소켓을 연다(백그라운드 탭의 벨 플래그가 유지되도록, 그리고 페이지당 프로세스 하나).

---

## 프론트엔드 훅: `useWebSocket`

### 위치

`web/src/hooks/useWebSocket.ts`

### 용도

범용 WebSocket 연결 훅. 현재 **Dashboard의 메트릭 스트리밍**에서만 사용된다. 다른 WebSocket 사용처(로그, 컨테이너, 터미널)는 직접 WebSocket을 생성한다.

### 파라미터

```typescript
interface UseWebSocketOptions {
  url: string                   // WebSocket 경로 (예: '/ws/metrics')
  onMessage?: (data: any) => void  // 메시지 수신 콜백
  autoReconnect?: boolean       // 자동 재연결 여부 (기본: true)
  reconnectInterval?: number    // 재연결 간격 ms (기본: 3000)
}
```

### 반환값

```typescript
{
  connected: boolean           // 현재 연결 상태
  send: (data: any) => void    // 메시지 전송 함수
  ws: React.MutableRefObject<WebSocket | null>  // WebSocket 인스턴스 ref
}
```

### 연결 로직

1. `api.getToken()`으로 JWT 토큰 획득. 없으면 연결하지 않는다.
2. 현재 페이지 프로토콜에 따라 `ws:` / `wss:` 결정.
3. URL 구성: `${protocol}//${window.location.host}${url}?token=${token}`
4. 네이티브 `new WebSocket(wsUrl)` 생성.

### 자동 재연결 로직

```
[연결 성공] -> connected = true
[연결 끊김 (onclose)] -> connected = false
    -> autoReconnect = true 이면:
        -> setTimeout(connect, reconnectInterval) // 기본 3초
        -> 재연결 시도
    -> autoReconnect = false 이면:
        -> 재연결 하지 않음
```

- 재연결 시도 횟수 제한은 없다 (무한 재시도).
- 지수 백오프(exponential backoff)는 적용되지 않는다 (고정 간격).
- `onclose` 이벤트에서만 재연결 (오류 코드 구분 없음).

### 메시지 수신 처리

```typescript
ws.onmessage = (event) => {
  try {
    const data = JSON.parse(event.data)  // JSON 파싱 시도
    onMessage?.(data)
  } catch {
    onMessage?.(event.data)               // 실패 시 raw 데이터 전달
  }
}
```

### 메시지 전송

```typescript
const send = (data: any) => {
  if (ws.readyState === WebSocket.OPEN) {
    ws.send(typeof data === 'string' ? data : JSON.stringify(data))
  }
}
```

- 연결이 `OPEN` 상태일 때만 전송.
- 문자열은 그대로, 객체는 `JSON.stringify`로 직렬화하여 전송.

### 생명주기

- 컴포넌트 마운트 시 `connect()` 호출.
- 컴포넌트 언마운트 시 `ws.close()` 호출.
- `url`, `onMessage`, `autoReconnect`, `reconnectInterval` 의존성이 변경되면 기존 연결을 닫고 재연결한다.

---

## 엔드포인트 요약 비교

| 엔드포인트 | 방향 | 메시지 타입 | 프론트엔드 훅 | 자동 재연결 | 세션 유지 |
|-----------|------|------------|--------------|------------|----------|
| `/ws/metrics` | 서버->클라 | JSON Text | `useWebSocket` | 있음 (3초) | 없음 |
| `/ws/logs` | 서버->클라 | 평문 Text | 직접 관리 | 없음 (수동) | 없음 |
| `/ws/docker/containers/:id/logs` | 서버->클라 | Text (+`\n`) | 직접 관리 | 없음 | 없음 |
| `/ws/docker/containers/:id/exec` | 양방향 | Text | 직접 관리 | 없음 | 없음 |
| `/ws/docker/compose/:project/logs` | 서버->클라 | Text (+`\n`) | 직접 관리 | 없음 | 없음 |
| `/ws/terminal` | 양방향 | Binary + Text(resize) | 직접 관리 (`TerminalSession`) | 있음 (6회 백오프) | 있음 (PTY 영속) |
| `/ws/ai/attach` | 양방향 | Binary + Text(resize·latest·visible) | 직접 관리 (`TerminalSession`) | 있음 (6회 백오프) | 있음 (tmux 세션) |

---

## 라우트 등록 구조

```
e (Echo 루트)
├── /ws/metrics                           <- 항상 등록, 자체 JWT 검증
├── /ws/logs                              <- 항상 등록, 자체 JWT 검증
├── /ws/terminal                          <- 항상 등록, 자체 JWT 검증
├── /ws/ai/attach                         <- 항상 등록, 자체 인증
├── /ws/docker/containers/:id/logs        <- Docker 가용 시에만 등록
├── /ws/docker/containers/:id/exec        <- Docker 가용 시에만 등록
├── /ws/docker/compose/:project/logs      <- Docker 가용 시에만 등록
└── /api/v1/...                           <- REST API 라우트
```

모든 WebSocket 라우트는 Echo의 JWT 미들웨어(`mw.JWTMiddleware`) **바깥**에 등록된다. 각 핸들러가 쿼리 파라미터의 토큰을 자체적으로 검증한다.

---

## 연결 해제 감지 패턴

서버에서 클라이언트 연결 해제를 감지하는 공통 패턴:

```go
done := make(chan struct{})
go func() {
    defer close(done)
    for {
        if _, _, err := ws.ReadMessage(); err != nil {
            return  // 클라이언트 연결 해제
        }
    }
}()

// ... 메인 로직 ...

<-done  // 클라이언트 연결 해제까지 블로킹
```

- `/ws/metrics`: ticker 루프에서 `select` 문으로 `done` 채널 감시
- `/ws/logs`: `<-done`으로 블로킹 후 tail 프로세스 정리
- `/ws/docker/containers/:id/logs`: `<-done`으로 블로킹 후 logReader 닫기
- `/ws/docker/containers/:id/exec`: 입력 고루틴에서 ReadMessage 에러 시 hijacked 연결 닫기
- `/ws/docker/compose/:project/logs`: 컨텍스트 취소 후 `select`로 done/streamDone 대기
- `/ws/terminal`: for 루프에서 `ReadMessage` 에러 시 직접 return

---

## 클러스터 WebSocket 릴레이

### 개요

클러스터 환경에서 모든 WebSocket 엔드포인트는 `?node=X` 쿼리 파라미터를 지원한다. `node`가 로컬 노드가 아닌 경우, `WrapEchoWSHandler`가 클라이언트 연결을 업그레이드한 뒤 원격 노드의 WebSocket에 양방향으로 릴레이한다.

### 릴레이 동작

```
클라이언트 ←→ 로컬 노드 (WS 업그레이드) ←→ 원격 노드 (WS 다이얼)
```

1. 클라이언트가 `ws(s)://host/ws/terminal?ticket=<ws-ticket>&node=REMOTE_ID`로 연결
2. 로컬 노드가 `node` 파라미터 감지 → 운영자 확인(티켓은 여기서 소모, 실패하면 업그레이드 전 401) → 클라이언트 WS 업그레이드
3. 로컬 노드가 원격 노드의 WS 엔드포인트에 연결 — `?node=`·`?ticket=`·`?token=`은 떼고, JWT 대신 내부 프록시 헤더로 인증
4. 양방향 메시지 포워딩 (메시지 타입 보존)
5. 어느 한쪽이 닫히면 반대쪽도 닫기

### 내부 프록시 인증

클러스터 노드 간 WebSocket 릴레이 시 JWT 토큰 대신 내부 프록시 인증을 사용한다:

- **헤더**: `X-SFPanel-Internal-Proxy-V2` — 타임스탬프·nonce·`GET`·원격에 보내는 경로+쿼리에 대한 HMAC-SHA256 (nonce 재사용 거부). 운영자는 `X-SFPanel-Original-User`로 전달
- **키**: 대상에 따라 다르다. 매니저에게는 매니저들이 Raft로 복제하는 비밀, 에이전트에게는 그 에이전트의 키(복제 상태의 `agent_key/<id>`). 매니저들의 비밀로 서명한 헤더는 에이전트에 가지 않는다
- 원격 노드의 WS 핸들러는 내부 프록시 헤더를 먼저 확인하고(`auth.IsInternalProxyRequest`), 없으면 티켓·루프백 `?token=`을 본다(`auth.AuthenticateWSRequest`)
- 대상이 에이전트인데 그 키가 복제 상태에 없거나 패널 CA를 모르면 업그레이드 전에 `502`와 `{"error": "<이유>"}`로 거부한다 — 평문 `ws://`나 다른 키로 내려가지 않는다

### 릴레이 대상 엔드포인트

| 엔드포인트 | 설명 |
|-----------|------|
| `/ws/metrics?node=X` | 원격 노드 실시간 메트릭 |
| `/ws/logs?node=X` | 원격 노드 로그 스트리밍 |
| `/ws/terminal?node=X` | 원격 노드 터미널 접속 |
| `/ws/ai/attach?node=X` | 원격 노드 AI 세션 접속 (tmux) |
| `/ws/docker/containers/:id/logs?node=X` | 원격 노드 컨테이너 로그 |
| `/ws/docker/containers/:id/exec?node=X` | 원격 노드 컨테이너 셸 |
| `/ws/docker/compose/:project/logs?node=X` | 원격 노드 Compose 로그 |

### `node` 파라미터 처리

- `node` 미지정 또는 로컬 노드 ID → 로컬 핸들러 실행
- `node`가 원격 노드 → 릴레이 (원격 연결 시 `node` 파라미터 제거)
- 노드를 찾을 수 없음 → HTTP 400
- 노드가 응답하지 않음 → 하트비트 상태로 미리 거부하지 않는다. 업그레이드 뒤 원격 다이얼이 실패하면 소켓이 닫힌다

---

## 보안 고려사항

1. **Origin 검사 미비**: `CheckOrigin`이 모든 origin을 허용하므로 CSRF 공격에 노출될 수 있다. 프로덕션 환경에서는 허용 origin 목록 설정을 권장한다.
2. **토큰 URL 노출**: JWT가 쿼리 파라미터에 포함되어 서버 접근 로그에 기록될 수 있다.
3. **로그 소스 제한**: `/ws/logs`의 로그 소스는 화이트리스트 방식으로 제한되어 있어 임의 파일 접근은 차단된다.
4. **시스템 터미널 보안**: `/ws/terminal`은 호스트 셸에 직접 접근하므로 JWT 인증이 유일한 방어선이다.

---

## Server-Sent Events (SSE) 스트리밍

WebSocket 외에 **단방향 진행률 푸시** 용도로 SSE 엔드포인트 14개가 존재한다. REST API와 달리 `Content-Type: text/event-stream`을 반환하고, 장시간 실행되는 명령(설치, 업데이트, 이미지 풀 등)의 출력을 라인 단위로 스트리밍한다.

### 인증

표준 JWT 미들웨어(`Authorization: Bearer <JWT>`)가 적용된다. 쿼리 파라미터 토큰 방식은 쓰지 않는다 (일반 HTTP 요청이므로 헤더 전송에 제약이 없음).

### 라이프사이클

- 서버가 각 이벤트 후 `flusher.Flush()`를 명시적으로 호출하여 즉각 전송
- 클라이언트 연결 종료는 `ctx.Request().Context().Done()`으로 감지, 서브 프로세스에 SIGTERM 전파
- 예외: **패키지 트랜잭션**(`/packages/upgrade`, `/packages/install-stream`)의 apt는 요청의 자식이 아니라 transient 유닛(`sfpanel-apt-<id>`)에서 실행되므로, 연결 종료는 스트리밍만 끝낸다. `/packages/transaction/stream`으로 이어 받는다 (REST 스펙의 "패키지 트랜잭션" 참조)
- 종료 마커: 평문 스트림은 `data: [DONE]\n\n`, JSON 스트림은 `{"step":"complete"}` 또는 `{"phase":"complete"}`

### 엔드포인트 표

| 경로 | 메서드 | 용도 | 이벤트 스키마 |
|------|--------|------|-------------|
| `/api/v1/system/update` | POST | SFPanel 바이너리 자체 업데이트 (다운로드 → 체크섬 검증 → 교체 → 재시작) | JSON `{step, message}` — step: `downloading` / `verifying` / `extracting` / `replacing` / `restarting` / `complete` |
| `/api/v1/docker/images/pull` | POST | Docker 이미지 풀 | JSON (Docker Engine API 이벤트 그대로 포워딩) |
| `/api/v1/docker/compose/:project/up-stream` | POST | Compose 프로젝트 시작 | JSON `{phase, line}` — phase: `deploy` / `complete` |
| `/api/v1/docker/compose/:project/update-stream` | POST | Compose 이미지 풀 + 서비스 재생성 | JSON `{phase, line}` — phase: `pull` / `update` / `complete` |
| `/api/v1/packages/upgrade` | POST | 패키지 업그레이드 (패키지 트랜잭션) | 처음에 `id: <트랜잭션 id>`, 이후 평문 라인, 결과 한 줄 뒤 `[DONE]`. 15초 무출력 시 `: keepalive` |
| `/api/v1/packages/install-stream` | POST | 패키지 화면의 패키지 설치 (패키지 트랜잭션) | `/packages/upgrade`와 같음 |
| `/api/v1/packages/transaction/stream` | GET | 실행 중이거나 지난 패키지 트랜잭션 다시 받기 (`?id=`, `?skip=<받은 줄 수>`) | `/packages/upgrade`와 같음 |
| `/api/v1/packages/install-docker` | POST | Docker 엔진 설치 (get.docker.com 스크립트) | 평문 라인, 종료 시 `[DONE]` |
| `/api/v1/packages/install-node` | POST | Node.js/NVM 설치 | 평문 라인, 종료 시 `[DONE]` |
| `/api/v1/network/tailscale/install` | POST | Tailscale 설치 (공식 install.sh) | 평문 라인, 종료 시 `[DONE]` |
| `/api/v1/cluster/update` | POST | 클러스터 멀티노드 업데이트 오케스트레이션 (에이전트 물결 → 다른 매니저 한 대씩 → 리더) | JSON — 시작 `{"overall":"started","mode","total_nodes","waves","target"}`, 물결마다 `{"wave","waves","nodes"}`, 노드마다 `{node_id, node_name, step, message}` (step: `skipped` / `updating` / `waiting` / `online` / `transfer` / `error`), 끝 `{"overall":"complete","updated","failed","leader_restarting"}` 또는 `{"overall":"error","message",...}` |
| `/api/v1/docker/compose/:project/migrate` | POST | 스택 노드 간 콜드 이관 (소스 정지 → 패키징 → 전송 → disposition). 에이전트의 스택은 요청을 받은 매니저가 중개 | JSON `{phase, message, done}` — phase: `preflight` / `quiesce` / `package` / `transfer` / `finalize` / 종료 `done`; 실패 시 `rollback`(소스 복구 후) 또는 `error` |
| `/api/v1/docker/compose/:project/migrate-source` | POST | **클러스터 내부 전용** — 매니저가 이끄는 이관의 원본 세션 (정지 → 포장 → `ready` → 매니저의 결과를 기다림 → disposition 또는 되돌리기) | `/migrate`와 같은 JSON, 번들이 준비되면 `{"phase":"ready","session","sha256","bytes","done":false}` |
| `/api/v1/cluster/task-runs/:id/stream` | GET | 그룹 작업 실행의 진행. 매니저 전용, 받은 매니저가 자기 복제 상태에서 답함(리더로 전달하지 않음) | JSON — 처음 `{"type":"snapshot","run","nodes"}`, 그 뒤 `{"type":"node","node_id","record"}`·`{"type":"run","run"}`, 끝 `{"type":"end"}`. 15초 무출력 시 `: keepalive` |

### 메시지 예시

`/api/v1/system/update`:
```
data: {"step":"downloading","message":"Downloading v1.2.3 (amd64)..."}

data: {"step":"verifying","message":"Downloading checksums..."}

data: {"step":"complete","message":"Updated to v1.2.3. Restarting..."}
```

`/api/v1/packages/install-docker`:
```
data: >>> Downloading Docker install script from https://get.docker.com ...

data: + sh -c 'apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq docker-ce ...'

data: >>> Docker installation completed successfully!

data: [DONE]
```

`/api/v1/cluster/update` (rolling 모드, 에이전트 한 대와 매니저 두 대):
```
data: {"overall":"started","mode":"rolling","total_nodes":3,"waves":1,"target":"v1.2.3"}

data: {"wave":1,"waves":1,"nodes":["Agent"]}

data: {"node_id":"node-3","node_name":"Agent","step":"updating","message":"Starting update..."}

data: {"node_id":"node-3","node_name":"Agent","step":"waiting","message":"Waiting for the node to restart on v1.2.3..."}

data: {"node_id":"node-3","node_name":"Agent","step":"online","message":"Back on v1.2.3"}

data: {"node_id":"node-2","node_name":"Follower","step":"updating","message":"Starting update..."}

data: {"node_id":"node-2","node_name":"Follower","step":"waiting","message":"Waiting for the node to restart on v1.2.3..."}

data: {"node_id":"node-2","node_name":"Follower","step":"online","message":"Back on v1.2.3"}

data: {"node_id":"node-1","node_name":"Leader","step":"transfer","message":"Transferring leadership to Follower"}

data: {"node_id":"node-1","node_name":"Leader","step":"updating","message":"Updating this node..."}

data: {"overall":"complete","updated":3,"failed":0,"leader_restarting":true}
```

물결 안의 노드가 하나라도 실패하면 그 물결이 끝난 뒤 `{"overall":"error","message":"Wave 1 of 1 failed (Agent): the update stopped, and no manager was updated","updated":0,"failed":1}`로 끝나고, 매니저는 건드리지 않는다. 필드와 멈추는 경우 전체는 REST 스펙의 `POST /cluster/update` 참조.

`/api/v1/docker/compose/:project/migrate` (콜드 이관):
```
data: {"phase":"preflight","message":"Running pre-flight checks...","done":false}

data: {"phase":"quiesce","message":"Stopping source stack...","done":false}

data: {"phase":"package","message":"Packaging stack (data + images)...","done":false}

data: {"phase":"transfer","message":"Transferring to target...","done":false}

data: {"phase":"transfer","message":"Transferring to target... 512 / 2048 MiB (25%)","done":false}

data: {"phase":"finalize","message":"Applying source disposition (retain)...","done":false}

data: {"phase":"done","message":"Migration complete.","done":true}
```

`transfer` 단계는 진행률 갱신을 위해 위 예시처럼 증분 이벤트를 반복 전송한다: `data: {"phase":"transfer","message":"Transferring to target... 512 / 2048 MiB (25%)","done":false}`.

실패 시 패키징/전송 단계는 소스를 복구한 뒤 `{"phase":"rollback",...,"done":true}`를, 사전 점검 차단이나 그 외 실패는 `{"phase":"error",...,"done":true}`를 마지막으로 전송한다. 원본은 사전 점검에 차단이 없고, 대상이 사전 점검에 답했으며(`target-unreachable`이면 거부), 대상에 보낼 수 있을 때만 멈춘다 — 아니면 `pre-flight blocked: …` `error`로 끝나고 원본은 그대로 돈다. 요청 본문은 `{"targetNodeId","disposition","overwriteAcked","acknowledgedRisks","rateLimitMbps"}` (REST 스펙의 `POST /docker/compose/:project/migrate` 참조). `acknowledgedRisks` (선택) — 운영자가 승인한 위험 계층 항목의 문장 목록으로, 대상은 원본이 에이전트일 때만 보며 목록에 없는 위험 항목은 거부한다. `rateLimitMbps` (선택) — 전송 대역폭 상한(MiB/s), 0/미지정 시 무제한 (v0.51.0).

**에이전트의 스택**(`?node=<에이전트>`)은 요청을 받은 매니저가 실행하고, 스트림도 그 매니저의 것이다. 매니저는 `preflight`·`transfer`와 정지 전 거부를 보내고, 원본 세션의 `quiesce`·`package`와 마지막 `finalize`→`done`·`rollback`·`error`를 출력 정리만 거쳐 그대로 전달한다(`ready`는 전달하지 않음). 전송이 실패하면 원인을 끝이 아닌 `transfer` 이벤트로 먼저 보내고 원본의 마지막 이벤트가 뒤따른다:
```
data: {"phase":"transfer","message":"transfer/restore failed: target status Bad Request: {…}","done":false}

data: {"phase":"rollback","message":"transfer/restore failed; source restarted: the manager reports that the target did not take the stack","done":true}
```
원본에 결과를 전하지 못하거나 원본의 스트림이 끝을 말하기 전에 끊기면 매니저가 직접 `done`(대상이 받았을 때, `migrated to target (running); …`) 또는 `error`로 끝내며, 메시지는 `— check the source`로 끝난다.

`/api/v1/docker/compose/:project/migrate-source` (원본 세션, 클러스터 내부 전용): 본문 `{"targetNodeId","disposition","overwriteAcked"}`. 정지·포장 이벤트 뒤 번들이 준비되면 다음을 보내고, 매니저가 `…/migrate-source/bundle?session=`으로 번들을 가져가 `…/migrate-source/outcome?session=`(`imported`·`failed`·`unknown`)으로 결과를 알릴 때까지 최대 2시간 기다린다:
```
data: {"phase":"ready","session":"5f0c…e9a1","sha256":"9b2d…","bytes":2147483648,"done":false}
```
결과가 `imported`면 disposition을 적용해 `done`으로, `failed`면 스택을 다시 켜 `rollback`으로, `unknown`이면 멈춘 채 `error`로 끝난다. 결과 없이 스트림이 끝나거나 2시간이 지나면 번들이 통째로 나간 적이 없을 때만 다시 켜고, 나갔으면 대상에서 스택이 돌 수 있으므로 멈춘 채 `error`로 끝난다(REST 스펙의 `POST /docker/compose/:project/migrate-source` 참조).

`/api/v1/cluster/task-runs/:id/stream` (그룹 작업 실행, 에이전트 둘을 한 물결로):
```
data: {"type":"snapshot","run":{"id":"20261101-091500-3fa2c1","task_name":"web security updates","status":"running","waves":[["node-a1","node-a2"],["node-m2"],["node-m1"]],…},"nodes":{"node-a1":{"status":"pending"},"node-a2":{"status":"pending"},"node-m1":{"status":"pending"},"node-m2":{"status":"pending"}}}

data: {"type":"node","node_id":"node-a1","record":{"status":"running","steps":[{"status":"starting","job_id":"20261101-091500-3fa2c1-0","started_at":"2026-11-01T09:15:01Z"},{"status":"pending"}]}}

data: {"type":"node","node_id":"node-a1","record":{"status":"succeeded","steps":[{"status":"succeeded","job_id":"20261101-091500-3fa2c1-0","summary":"exit 0","changed":true,…},{"status":"succeeded",…}]}}

: keepalive

data: {"type":"run","run":{"id":"20261101-091500-3fa2c1","status":"succeeded","ended_at":"2026-11-01T09:21:40Z",…}}

data: {"type":"end"}
```

- `snapshot`의 `nodes`에는 실행의 모든 노드가 있다. 차례가 오지 않은 노드는 아직 기록이 없어 `{"status":"pending"}`으로 채워 보내고, 그 노드가 시작하면 `node` 이벤트가 온다.
- 받은 매니저가 자기 복제 상태를 1초마다 읽어, 바뀐 노드 기록마다 `node`(노드 ID순), 그다음 머리가 바뀌었으면 `run`을 보낸다. 레코드 모양은 REST 스펙의 `GET /cluster/task-runs/:id`와 같다.
- 실행이 끝나 있으면 `snapshot` 바로 뒤에 `end`가 온다. 기록이 정리되어 사라져도 `end`로 끝난다. 없는 실행은 스트림을 열기 전에 `404 TASK_RUN_NOT_FOUND`(JSON).
- 리더로 전달하지 않으므로 리더가 바뀌어도 끊기지 않는다. 받은 매니저가 재시작해 끊기면 다른 매니저(또는 같은 매니저)에서 다시 열어 `snapshot`부터 받는다. 패널이 종료될 때는 이 스트림을 끊는다(`isStreamingEndpoint`).
- 노드의 출력은 스트림에 없다. 단계마다 `GET /cluster/task-runs/:id/nodes/:node/steps/:n/output?skip=`으로 노드에서 가져온다.
- **에이전트 설치도 이 스트림을 쓴다.** SSH 설치(`POST /cluster/agent-installs`)는 실행 기록(`run.kind: "agent-install"`)으로 남으므로 따로 스트림이 없다. `nodes`의 키는 노드 ID가 아니라 행 키(`s1`, `s2` …)이고, 행 기록에는 다섯 국면의 `steps`와 `host`·`ip`·`node_id`·`awaiting`(`host_key`·`check`·`standalone`·`review`)·`host_key`·`check_url`·`reason`·`reason_details`가 실린다(머리에는 `credentials_until`). 인증 정보는 어디에도 없다. 운영자의 답(호스트 키·단독 패널·설치 계속·다시 확인·되돌리기)은 REST(`/cluster/agent-installs/:id/…`)로 보내고 그 결과가 이 스트림의 `node`·`run`으로 온다. 국면 출력은 같은 출력 라우트(`…/nodes/<행>/steps/<국면>/output`)를 리더가 자기 메모리의 세션에서 답한다(세션이 없으면 `404 AGENT_INSTALL_LOG_GONE`).

### 클러스터 프록시

SSE 엔드포인트에 `?node=X`가 오면 `ClusterProxyMiddleware`가 gRPC 프록시 대신 **HTTP 직접 릴레이**로 처리한다 (스트리밍 특성 때문에 gRPC 단일-응답 모델이 맞지 않음). 타임아웃 5분, `/cluster/update`와 스택 이관(`/migrate`, 원본 세션 `/migrate-source`)은 2시간 — 모든 물결과 매니저를 거치는 클러스터 업데이트와 큰 이관은 5분을 넘기고, 원본 세션은 전송이 끝날 때까지 결과를 기다린다 (`config.yaml` 조정 불가, 코드에 고정 — `proxy.go`의 `relayWindowFor`). 릴레이 식별은 경로의 `-stream` 접미사 또는 `/system/update`, `/appstore/.../install` 같은 화이트리스트. 예외로 `?node=`가 에이전트인 `/migrate`(와 `/migrate/preflight`)는 중계하지 않고 요청을 받은 매니저가 실행한다 — 에이전트는 다른 노드로 보낼 수 없으므로 매니저가 그 스택을 중개한다. 그룹 작업 실행 스트림(`/cluster/task-runs/:id/stream`)은 어느 매니저든 답하므로 `?node=`가 필요 없다. 붙이면 다른 SSE처럼 5분 릴레이로 그 매니저에 간다.

### 프론트엔드 소비

`lib/api.ts`의 `readSSEStream(url, body, onEvent)` 헬퍼가 `fetch`로 POST 후 응답 바디를 `ReadableStream`으로 받아 라인 단위 파싱:

```typescript
await api.readSSEStream('/system/update', null, (event) => {
  if (event.step === 'complete') close()
  else updateProgress(event.message)
})
```
