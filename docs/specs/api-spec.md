# SFPanel API 스펙

> 라우트 목록 동기화: 2026-09-25 · 기준 버전: v0.78.0 (`internal/api/router.go` 기준 등록 라우트 320개 — REST/SSE 312 + WebSocket 8, SPA catch-all 제외)
> 아래 요약표는 등록된 라우트를 모두 싣습니다. 개별 엔드포인트의 요청·응답 상세는 기능이 추가된 시점에 작성되어, 최근 버전의 세부 필드가 빠져 있을 수 있습니다.
>
> 권한 있는 출처는 `internal/api/router.go`이며, 변경 요약은 `CHANGELOG.md`를 참조하세요. 본 문서가 코드와 어긋날 경우 코드를 우선시합니다.

## 개요

### 기본 URL
```
/api/v1
```

### 인증 방식
- **JWT Bearer Token**: 보호된 엔드포인트는 HTTP 헤더에 `Authorization: Bearer <JWT>` 필요
- **WebSocket 인증**: 쿼리 파라미터 `?token=<JWT>`로 인증
- 토큰은 로그인 또는 초기 셋업 시 발급
- 토큰 만료 시간은 서버 설정 `config.yaml`의 `auth.token_expiry`로 결정 (기본값: 24시간)

### 응답 형식
모든 REST API 응답은 통일된 JSON 형식을 따릅니다.

**성공 응답:**
```json
{
  "success": true,
  "data": { ... }
}
```

**실패 응답:**
```json
{
  "success": false,
  "error": {
    "code": "ERROR_CODE",
    "message": "사람이 읽을 수 있는 에러 메시지",
    "details": { "unit": "corosync.service" }
  }
}
```

`details`(선택, 문자열 맵)는 코드의 번역 문장이 이름을 부르는 대상 — 유닛, VMID, 장치, 저장소 — 이다. 웹 클라이언트는 이를 i18next 보간 값으로 넘긴다(`translate(key, fallback, details)`). 응답을 만드는 쪽은 `response.FailWith(c, status, code, message, details)`.

**경고:** 작업은 이루어졌지만 함께 알릴 문제가 있으면 성공 응답의 `data`에 `warnings` 배열(`[{ "code", "message", "details" }]`, `response.Warning`)이 실린다. 예: 구독 없는 Proxmox 엔터프라이즈 저장소가 401로 거부해도 설치는 나머지 저장소로 진행하고 `APT_REPO_UNAUTHORIZED` 경고를 남긴다. 화면은 에러와 같은 방식으로 코드에 따라 번역해 토스트로 보여 준다(`web/src/lib/warnings.ts`).

### 공통 에러 코드
| 코드 | HTTP 상태 | 설명 |
|------|-----------|------|
| `MISSING_TOKEN` | 401 | Authorization 헤더 누락 |
| `INVALID_TOKEN` | 401 | 유효하지 않거나 만료된 JWT 토큰 |
| `INVALID_REQUEST` | 400 | 잘못된 요청 본문 |
| `MISSING_FIELDS` | 400 | 필수 필드 누락 |

(전체 150+ 에러 코드는 `internal/api/response/errors.go` 참조.)

### 호스트 보호 코드 (Proxmox VE 등)

호스트나 그 위의 게스트를 망가뜨릴 변경을 거부할 때 쓰는 코드다. HTTP 상태는 호출하는 쪽이 정하며, 아래는 일반적인 값이다. `details`의 키가 번역 문장에 들어간다.

| 코드 | 일반적인 HTTP 상태 | details | 의미 |
|------|-------------------|---------|------|
| `SERVICE_PROTECTED` | 403 | `unit`, `hint` | 호스트에 필수인 유닛의 중지·재시작·비활성화 거부 (ifupdown 호스트의 networking, Proxmox VE의 corosync·pve-cluster·watchdog-mux 등) |
| `SERVICE_CONFIRM_REQUIRED` | 409 | `unit` | 유닛 이름을 입력하는 확인(`?confirm=<unit>`)이 필요 |
| `PROCESS_PROTECTED` | 403 | `name` | 노드를 리셋하거나 클러스터에서 떨어뜨리는 프로세스(watchdog-mux, corosync, pmxcfs, pve-ha-*)에 대한 시그널 거부 |
| `SERVICE_HOLDS_SESSIONS` | 403 | — | 계정의 터미널 세션이 모두 그 유닛에서 돈다. 멈추면 한꺼번에 끝난다 |
| `PROCESS_HOLDS_SESSIONS` | 403 | — | 위와 같은 세션들을 담고 있는 tmux 서버에 대한 시그널 거부 |
| `PROCESS_ESSENTIAL` | 403 | — | init·패널 자신·패널이 띄운 프로그램에 대한 시그널·우선순위 변경 거부 |
| `PROCESS_IS_GUEST` | 409 | `vmid` | 그 프로세스는 VM `<vmid>`이다. `qm shutdown`/`qm stop <vmid>`을 쓴다 |
| `DISK_GUEST_VOLUME` | 409 | `device`, `owner` | 게스트의 볼륨(zvol, 게스트 LV, QEMU가 열고 있는 장치 등)에 대한 변경 거부 |
| `DISK_BOOT_PARTITION` | 409 | `device` | EFI 시스템 / BIOS 부트 / proxmox-boot 파티션에 대한 변경 거부 |
| `LV_HAS_DEPENDENTS` | 409 | `lv` | 씬 볼륨이 남아 있는 씬 풀의 삭제 거부 |
| `LV_SHRINK_CONFIRM_REQUIRED` | 409 | `lv` | 크기를 줄이는 변경은 명시적 확인이 필요 |
| `SWAP_UNSUPPORTED_FS` | 400 | `fs` | 스왑 파일을 둘 수 없는 파일 시스템(ZFS 등) |
| `FIREWALL_MANAGED_BY_PVE` | 409 | — | Proxmox VE 호스트에서 ufw 변경 거부 (방화벽은 pve-firewall 소관) |
| `DOCKER_ON_PVE` | 409 | — | Proxmox VE 호스트에 Docker 설치 거부 |
| `INTERFACE_NOT_MANAGED` | 409 | - | netplan이 다루지 않는 인터페이스(도커 브리지, VPN 등)의 설정 변경 거부 (v0.112.0+) |
| `NETWORK_READ_ONLY` | 409 | `stack` | 패널이 쓰지 않는 네트워크 스택(netplan이 아님, Proxmox VE가 관리)에서 네트워크 변경 거부 |
| `WG_RESOLVCONF_MISSING` | 409 | `iface` | WireGuard 설정에 `DNS =`이 있는데 resolvconf 제공자가 없음 |
| `TAILSCALE_ROUTE_OVERLAP` | 409 | `prefix`, `peer` | 경로를 받아들이면 직접 연결된 LAN이 터널로 빨려 들어감 |
| `APT_REPO_UNAUTHORIZED` | (경고) | `uri` | 저장소가 401로 거부 (구독 없는 Proxmox 엔터프라이즈 저장소) |
| `APT_REPO_FAILED` | (경고) | `uri` | 그 밖의 이유로 갱신하지 못한 저장소 |

### SSE (Server-Sent Events) 스트리밍

일부 POST 엔드포인트는 `Content-Type: text/event-stream`으로 장시간 작업의 진행률을 스트리밍합니다. 주로 설치/업데이트/이미지 풀/Compose up·update에 사용. 표준 `Authorization: Bearer` 헤더로 인증하며, 서버는 각 이벤트 후 명시적으로 flush합니다. 종료 마커는 `data: [DONE]` (평문) 또는 `{"step":"complete"}` / `{"phase":"complete"}` (JSON). 자세한 엔드포인트·스키마는 `docs/specs/websocket-spec.md`의 "Server-Sent Events 스트리밍" 섹션 참조.

### 조건부 라우트 등록

- **Docker 라우트** (`/api/v1/docker/*`, `/ws/docker/*`): 모든 노드에 등록됩니다 (v0.78.9+). Docker 소켓(`docker.socket`, 기본 `/var/run/docker.sock`)이 없는 동안에는 `503 DOCKER_UNAVAILABLE`로 답하고, 소켓이 생기면(패키지 화면에서 Docker를 설치하는 등) 재시작 없이 연결합니다. 그 전에는 부팅 때 소켓에 접속하지 못하면 등록되지 않아 404였습니다. `/api/v1/packages/docker-status`로 현재 상태 확인 가능.

### 클러스터 프록시

클러스터가 활성화되어 있으면 모든 보호 라우트가 `?node=<nodeID>` 쿼리 파라미터를 지원합니다. 대상 노드가 현재 노드가 아닐 때 `ClusterProxyMiddleware`(`internal/api/middleware/proxy.go`)가 요청을 해당 노드로 포워딩합니다.

| 요청 유형 | 전송 방식 | 타임아웃 |
|-----------|----------|----------|
| 일반 REST | gRPC `ClusterService.ProxyRequest` | 30초 |
| SSE(`-stream` 접미사 또는 `/system/update`, `/appstore/.../install` 등) | HTTP 직접 릴레이 | 5분 (`/cluster/update`, 스택 이관 `/migrate`와 원본 세션 `/migrate-source`는 2시간) |
| 파일 전송(`/files/download`·`/files/upload`·`/system/backup`·`/system/restore`·`/docker/compose/migrate-import`·`/migrate-source/bundle`·`/ai/sessions/:id/upload`) | HTTP 직접 릴레이 | 30분 |
| WebSocket | `WrapEchoWSHandler` 양방향 프록시 | WS 생명주기 전체 |

`?node=` 요청이 다른 노드로 갈 때 사용자의 자격 증명은 실리지 않습니다. `Authorization`·`Cookie`·`X-CSRF-Token` 헤더와 `?token=`·`?ticket=`(그리고 `?node=`)를 떼어 내고, 운영자는 감사 로그용 `X-SFPanel-Original-User` 헤더로만 전달됩니다. 받는 노드의 인증은 전송 방식에 따라 다릅니다.

- **gRPC `ProxyRequest`**: 클러스터 mTLS로 대상의 gRPC 서버에 닿고, 대상이 자기 루프백 홉에 **자기가 받는 키로** 서명합니다(매니저는 매니저들의 비밀, 에이전트는 자기 키). 보내는 노드는 서명하지 않습니다.
- **HTTP 직접 릴레이와 WebSocket**: 보내는 매니저가 `X-SFPanel-Internal-Proxy-V2` 헤더(타임스탬프·nonce·메서드·경로+쿼리에 대한 HMAC-SHA256, nonce 재사용 거부)를 **대상의 키로** 서명합니다 — 매니저에게는 매니저들의 비밀, 에이전트에게는 그 에이전트의 키. 매니저들의 비밀로 서명한 헤더는 에이전트에 가지 않습니다.

매니저들의 비밀은 Raft로 복제하는 무작위 비밀이고, 모든 매니저가 그것을 받아들이게 되면 리더가 전환을 기록합니다. 그 전까지는 이전 방식인 클러스터 CA 인증서의 SHA-256으로 서명하며, 이 값은 전환 뒤 2분까지만 받습니다. 에이전트는 전환이 기록되고 5분이 지난 뒤에야 등록됩니다 — 에이전트도 CA 인증서를 받으므로, 그때는 이전 방식이 어디서도 통하지 않아야 합니다.

**JWT 키 교체** (`POST /cluster/rotate/jwt`): 리더가 클러스터의 새 JWT 키를 복제 상태에 쓰면 모든 매니저가 그 키로 바꾸면서 자기 노드의 갱신 토큰을 모두 지우고 WS 티켓을 비웁니다. 교체 전에 발급된 액세스 토큰·갱신 토큰·WS 티켓은 모든 매니저에서 `401`이 되고, 요청한 운영자를 포함해 모두 다시 로그인합니다. 이미 열린 터미널·로그 스트림 같은 연결은 끊지 않습니다. 에이전트에는 JWT 키가 없어 바뀌는 것이 없습니다.

**프록시 비밀 재교체** (`POST /cluster/rotate/proxy`): 리더가 다음 세대의 매니저 비밀을 복제 상태에 씁니다. 모든 매니저가 하트비트로 그것을 받아들였다고 알린 뒤에야 리더가 전환을 기록하고, 그때부터 모두 새 비밀로 서명합니다. 이전 비밀은 전환 뒤 2분까지(각 노드의 시계) 받고, 리더가 전환 5분 뒤 복제 상태에서 지웁니다. 어느 노드도 더 오래된 세대로 돌아가지 않으며, 열린 세션과 연결은 끊기지 않습니다.

**에이전트 키 교체** (`POST /cluster/rotate/agent-keys`): 에이전트마다 새 키를 리더와의 mTLS 연결(gRPC `RotateAgentKey`)로 받습니다. 에이전트가 새 키를 저장하고 그 키로 만든 증명으로 확인한 뒤에만 리더가 매니저들이 서명하는 키(`agent_key/<id>`)를 새 키로 바꾸며, 에이전트는 이전 키를 2분 더 받습니다. 그 전까지 매니저는 이전 키로 서명하므로 중계가 끊기지 않고, 오프라인 에이전트는 돌아와 첫 하트비트에 옮깁니다. 두 교체의 단계는 `GET /cluster/rotation`으로 봅니다.

#### `?node=`가 에이전트일 때

에이전트(`cluster.role: agent`)는 Raft 밖의 노드입니다. 로그인·계정·클러스터 관리 라우트가 없고, 자기 매니저가 그 에이전트의 키로 서명한 요청만 받습니다 (`docs/specs/cluster-ops.md`의 "Agents").

- `/api/v1/auth/*`는 `?node=`가 무엇을 가리키든 브라우저가 접속한 노드가 처리합니다 — 세션·리프레시 행·쿠키가 그 노드의 것입니다.
- `/api/v1/cluster/*`는 대상이 에이전트이면 중계하지도, 이 매니저가 대신 실행하지도 않고 `409 CLUSTER_ROUTE_NOT_ON_AGENT`로 거부합니다. 노드 목록·상태처럼 클러스터 전체의 것은 `?node=` 없이 매니저에게 묻습니다.
- 스택 이관의 시작점 `POST /docker/compose/:project/migrate`와 `…/migrate/preflight`는 에이전트로 중계하지 않고, `/auth/*`처럼 요청을 받은 매니저(브라우저가 접속한 매니저)가 실행합니다. 에이전트는 다른 노드로 보낼 수 없으므로(다른 노드의 키가 없고, 어느 노드도 에이전트가 보낸 것을 받지 않음) 그 매니저가 에이전트의 원본 세션(`…/migrate-source`)으로 번들을 받아 대상에 넘깁니다. 이 매니저는 자기 Docker를 쓰지 않으므로 Docker가 없어도 됩니다. 이관의 다른 라우트(`migrate-import`, `migrate/target-info`, 원본 세션)는 다른 라우트처럼 중계됩니다.
- 에이전트로 서명할 키가 복제 상태에 없거나 에이전트 패널의 CA를 모르면 중계를 보내지 않습니다. 매니저들의 비밀로 대신 서명하거나 평문 HTTP로 내려가지 않습니다.
- 앱스토어 고급 설치(`POST /appstore/apps/:id/install`, `"advanced": true`)는 매니저가 운영자의 비밀번호를 확인한 뒤에만 중계합니다. 비밀번호는 에이전트로 가지 않습니다: 매니저는 본문에서 `password` 키를 대소문자와 상관없이 모두 지우고, 확인했다는 증명(`X-SFPanel-Step-Up` — 그 에이전트의 키로 만든 HMAC으로, 이 중계 요청의 `X-SFPanel-Internal-Proxy-V2` 헤더와 보내는 본문에 묶임)을 붙입니다. 에이전트는 증명이 없거나 맞지 않는 고급 설치를 `403 INVALID_CREDENTIALS`로 거부합니다 — 증명을 보내지 않는 이전 릴리스의 매니저를 거친 요청이 그렇습니다. 매니저 쪽 거부(`400`·`403`·`429`)는 설치 API 항목을 보세요.

| 코드 | HTTP 상태 | 의미 |
|------|-----------|------|
| `CLUSTER_TOKEN_KIND` | 400 | 참가 토큰이 다른 종류의 노드용이다(에이전트 토큰으로 매니저 가입, 또는 그 반대). 거부된 토큰은 소모되지 않는다. 지금 이 코드로 답하는 라우트는 없다: 웹의 가입(`POST /cluster/join`)은 이 거부를 다른 가입 실패처럼 `INTERNAL_ERROR`와 사유 문장으로 알린다 |
| `CLUSTER_MAX_AGENTS` | 400 | 에이전트가 이미 리더의 `cluster.max_agents`(기본 100)대라 에이전트 토큰을 만들 수 없다 |
| `CLUSTER_ROUTE_NOT_ON_AGENT` | 409 | `?node=`가 에이전트를 가리키는 `/cluster/*` 요청 |
| `CLUSTER_AGENT_AUTH_FAILED` | 502 | 에이전트로 서명할 키가 복제 상태에 없거나, 에이전트가 요청을 401로 거부했다 — 에이전트의 시계가 이 매니저와 30초 넘게 어긋나면 서명이 거부된다(양쪽 NTP 확인). 401을 그대로 넘기면 브라우저가 이 매니저의 세션을 끝내므로 502로 바꾼다 |
| `CLUSTER_AGENT_PANEL_INSECURE` | 502 | 에이전트 패널의 CA가 복제 상태에 없어 평문 HTTP로만 중계할 수 있다 — 보내지 않는다 |
| `CLUSTER_NODE_UNREACHABLE` | 502 | 이 매니저가 최근 3분 안에 한 도달 검사에서 그 에이전트에 닿지 못했다 — 다이얼해 시간 초과를 기다리지 않고 바로 거부한다. `details.name`은 노드 이름(없으면 ID)이다. 그 에이전트와 같은 망(LAN·Tailscale)에 있는 매니저의 화면에서 열면 된다. 검사 결과가 없거나 오래됐거나 그 에이전트를 검사하지 않았으면, 그리고 대상이 매니저이면 지금처럼 중계를 시도한다 |
| `CLUSTER_ANSWER_LOST` | 504 | 무언가를 바꾸는 요청(GET·HEAD가 아닌 것)을 다른 노드에 보냈는데 답이 오기 전에 연결이 끊겼다 — 이미 처리됐을 수 있으므로 다시 보내지 않는다(읽는 요청은 새 연결로 한 번 더 보낸다). `details.name`은 노드 이름이다. 확인한 뒤 다시 요청한다. |

WebSocket 중계는 업그레이드 전에 같은 이유로 거부하며, 이때 응답은 `502`와 `{"error": "<이유>"}`입니다. `CLUSTER_NODE_UNREACHABLE`만은 HTTP 요청과 같은 오류 봉투(`{"success": false, "error": {"code", "message", "details"}}`)로 답합니다.

### 감사 로그 제외

AuditMiddleware는 **비-GET/HEAD/OPTIONS** 요청만 기록합니다. `/api/v1/auth/login`, `/api/v1/auth/setup`은 비밀번호 보호를 위해 제외됩니다. `POST /api/v1/alerts/connection/telegram`은 거절된 것만 기록합니다: 알림을 연결하는 화면이 대화방을 찾는 동안 몇 초마다 부르고, 바꾸는 것이 없습니다.

---

## 인증 API (`/api/v1/auth`)

### POST /api/v1/auth/login
사용자 로그인 및 JWT 토큰 발급.

- **인증 필요**: 아니오 (공개 엔드포인트)

**Request Body:**
```json
{
  "username": "string",
  "password": "string",
  "totp_code": "string",      // 선택 (2FA 활성화 시 필수)
  "recovery_code": "string"   // 선택 (totp_code 대신 1회용 복구 코드로 로그인, v0.34.0+)
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "token": "eyJhbGciOiJIUzI1NiIs..."
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | username 또는 password 누락 |
| `INVALID_CREDENTIALS` | 401 | 잘못된 사용자명/비밀번호 |
| `TOTP_REQUIRED` | 400 | 2FA가 활성화되어 있으나 totp_code 누락 |
| `INVALID_TOTP` | 401 | 잘못된 2FA 코드 또는 잘못된/소진된 복구 코드 |

> **복구 코드 로그인 (v0.34.0+)**: `recovery_code`가 제공되면 `totp_code` 대신 사용됩니다. 유효한 코드는 사용 시 1회 소진됩니다. 코드는 SHA-256 해시로 저장되며 클러스터 관리자의 경우 Raft FSM으로 복제됩니다 — 팔로워에서 코드 소진은 leader write이므로, 팔로워 노드에서의 복구 로그인은 "리더 노드를 사용하라"는 안내와 함께 거부될 수 있습니다.

---

### GET /api/v1/auth/setup-status
초기 셋업 필요 여부 확인 (관리자 계정 존재 여부).

- **인증 필요**: 아니오 (공개 엔드포인트)

**Query Parameters:** 없음

**Response (200):**
```json
{
  "success": true,
  "data": {
    "setup_required": true
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `setup_required` | boolean | `true`이면 관리자 계정이 없어 셋업 필요 |

---

### POST /api/v1/auth/setup
초기 관리자 계정 생성. 관리자 계정이 이미 존재하면 실패.

- **인증 필요**: 아니오 (공개 엔드포인트, 1회용)

**Request Body:**
```json
{
  "username": "string",
  "password": "string"
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "token": "eyJhbGciOiJIUzI1NiIs..."
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | username 또는 password 누락 |
| `WEAK_PASSWORD` | 400 | 비밀번호 8자 미만 |
| `ALREADY_SETUP` | 409 | 관리자 계정이 이미 존재 |

---

### POST /api/v1/auth/2fa/setup
2FA(TOTP) 시크릿 생성. QR 코드 등록용 시크릿과 URL 반환.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "secret": "JBSWY3DPEHPK3PXP",
    "url": "otpauth://totp/SFPanel:admin?secret=JBSWY3DPEHPK3PXP&issuer=SFPanel"
  }
}
```

---

### POST /api/v1/auth/2fa/verify
2FA 활성화를 위한 코드 검증 및 시크릿 저장.

- **인증 필요**: 예

**Request Body:**
```json
{
  "secret": "string",
  "code": "string"
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "2FA enabled successfully"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | secret 또는 code 누락 |
| `INVALID_TOTP` | 400 | 잘못된 2FA 코드 |

---

### DELETE /api/v1/auth/2fa
2FA 비활성화. 비밀번호 + **현재 TOTP 코드**(2FA가 켜진 경우)를 재확인한 뒤 `totp_secret`을 제거하고, 함께 복구 코드도 비웁니다(2FA 없이는 무의미하므로). 세션만 탈취한 공격자가 계정을 비밀번호-only로 다운그레이드하는 것을 막기 위해 물리적 인증기(TOTP)가 요구됩니다 (v0.38.0).

- **인증 필요**: 예

**Request Body:**
```json
{
  "password": "string",
  "totp_code": "string"   // 2FA가 활성 상태이면 필수
}
```

**Response (200):** `{ "success": true, "data": { "message": "..." } }`

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | password 누락 |
| `INVALID_PASSWORD` | 401 | 비밀번호 불일치 |
| `TOTP_REQUIRED` | 400 | 2FA 활성 상태인데 totp_code 누락 |
| `INVALID_TOTP` | 401 | 잘못된 현재 2FA 코드 |
| `RATE_LIMITED` | 429 | per-IP 시도 제한 초과 |

> 클러스터 관리자 계정은 FSM 쓰기이므로 팔로워에서 호출 시 리더로 프록시됩니다.

---

### POST /api/v1/auth/2fa/recovery
2FA 복구 코드 한 세트를 새로 생성 (이전 세트는 무효화). 평문 코드는 **응답에서 1회만** 반환되며 이후 조회 불가. 2FA가 먼저 활성화되어 있어야 합니다.

- **인증 필요**: 예
- **Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "codes": ["ABCDE-FGHIJ", "..."]
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 2FA가 비활성 상태 (먼저 활성화 필요) |
| `USER_NOT_FOUND` | 404 | 사용자 없음 |

> 코드는 SHA-256 해시로 저장되고 클러스터 관리자는 Raft FSM으로 복제됩니다(팔로워는 리더로 프록시). 계정 record와 분리되어 있어 비밀번호/TOTP 변경이 복구 코드를 지우지 않습니다.

---

### POST /api/v1/auth/2fa/recovery/take
매니저끼리만 부른다(내부 프록시 인증이 없으면 403). 리더가 아닌 매니저에서 복구 코드로 로그인할 때, 그 매니저가 코드의 SHA-256(`hash`)을 보내면 리더가 클러스터의 목록에서 지우고 `{"taken": true|false}`로 답한다. 리더에게 물을 수 없으면 로그인은 503 `RECOVERY_NEEDS_LEADER`(`details.name` = 리더 이름)로 거절된다.

### GET /api/v1/auth/2fa/recovery/status
복구 코드 존재 여부와 남은 개수 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "generated": true,
    "remaining": 8
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `generated` | boolean | 복구 코드가 1개 이상 존재하는지 |
| `remaining` | number | 미사용 복구 코드 수 |

---

### POST /api/v1/auth/change-password
비밀번호 변경.

- **인증 필요**: 예

**Request Body:**
```json
{
  "current_password": "string",
  "new_password": "string"
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Password changed successfully"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | 현재/새 비밀번호 누락 |
| `WEAK_PASSWORD` | 400 | 새 비밀번호 8자 미만 |
| `INVALID_PASSWORD` | 401 | 현재 비밀번호 불일치 |
| `USER_NOT_FOUND` | 404 | 사용자를 찾을 수 없음 |

---

### POST /api/v1/auth/reset-password
현재 비밀번호 없이 새 비밀번호를 설정한다 (v0.93.1+). `sudo sfpanel reset-password` 전용이다.

- **인증 필요**: 예 — 호출자가 `sfpanel-cli`여야 한다. 최초 설정이 이 이름을 계정으로 받지 않으므로, 이 이름의 토큰은 매니저의 JWT 비밀(`/etc/sfpanel/config.yaml`, root만 읽음)로 서명된 것이다. 브라우저 세션은 거부된다(`password_reset#not_cli` 감사 행). 이는 "API로는 현재 비밀번호 없이 바꿀 수 없다"는 규칙일 뿐, 탈취된 세션에 대한 방어선은 아니다 — 세션만으로 root 터미널을 열어 이 명령을 실행할 수 있다.
- 이 이름의 계정이 (설정이 막기 전에) 이미 있으면 거부한다(`password_reset#reserved_name` 감사 행).
- **클러스터**: 팔로워는 리더로 넘긴다. 계정이 FSM에 있기 때문이다. 에이전트에는 이 경로가 없다.
- 2FA는 그대로 두고, 처리한 노드의 리프레시 세션을 끝낸다(`change-password`와 같음). 성공은 감사 행 `/api/v1/auth/password_reset#cli`(대상 계정 이름)로 남는다.

**Request Body:**
```json
{
  "username": "string (생략 시 계정이 하나뿐이면 그 계정)",
  "new_password": "string"
}
```

**Response (200):**
```json
{ "success": true, "data": { "username": "admin" } }
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `PERMISSION_DENIED` | 403 | 호출자가 CLI가 아님, 또는 `sfpanel-cli`라는 계정이 있음 |
| `MISSING_FIELDS` | 400 | 새 비밀번호 누락, 또는 이름 생략 시 계정이 하나가 아님 |
| `WEAK_PASSWORD` | 400 | 비밀번호 규칙 불충족 (12자 이상, 72바이트 이하, 흔한 비밀번호 아님) |
| `USER_NOT_FOUND` | 404 | 사용자를 찾을 수 없음 |

---

## 설정 API (`/api/v1/settings`)

### GET /api/v1/settings
전체 설정 조회. 기본값과 DB에 저장된 값을 병합하여 반환. 서버마다의 값이다(복제되지 않음) — 클러스터에서는 `?node=`의 서버가 답한다.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "terminal_timeout": "30",
    "max_upload_size": "1024"
  }
}
```

설정 키 (PUT으로 쓸 수 있는 것은 이 둘뿐):
| 키 | 기본값 | 허용 범위 | 설명 |
|----|--------|-----------|------|
| `terminal_timeout` | `"30"` | 정수 0–1440 | 유휴 임시 셸(PTY)을 닫는 시간 (분). `"0"`이면 닫지 않음. tmux 세션에는 쓰이지 않음 |
| `max_upload_size` | `"1024"` | 정수 1–1024 | `POST /files/upload`가 받는 본문 상한 (MB, MiB 단위로 셈). 기본값이 최댓값 |

에러 응답:
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `DB_ERROR` | 500 | 설정을 읽지 못함 |

---

### PUT /api/v1/settings
설정 업데이트. 키-값 쌍으로 전달하며, 기존 키는 덮어쓰기.

- **인증 필요**: 예

**Request Body:**
```json
{
  "settings": {
    "terminal_timeout": "60"
  }
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Settings updated"
  }
}
```

**에러 응답:** 키를 모두 검사한 뒤에 쓰며, 하나라도 거절되면 아무것도 쓰지 않는다(한 트랜잭션).
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 본문을 읽을 수 없음, 쓸 수 없는 키(`terminal_timeout`·`max_upload_size` 밖), 또는 값이 1000바이트 초과 |
| `EMPTY_SETTINGS` | 400 | settings 객체가 비어있음 |
| `INVALID_VALUE` | 400 | 정수가 아님("must be an integer"), 또는 범위 밖 — `terminal_timeout` 0–1440 ("must be 0 (never) or 1..1440 minutes"), `max_upload_size` 1–1024 ("must be 1..1024 MB") |
| `DB_ERROR` | 500 | 저장 실패 (롤백됨) |

---

## 시스템 API (`/api/v1/system`)

### GET /api/v1/system/info
시스템 호스트 정보, 현재 메트릭, 패널 버전 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "host": {
      "hostname": "string",
      "os": "string",
      "platform": "string",
      "kernel": "string",
      "uptime": 123456,
      "num_cpu": 4
    },
    "metrics": {
      "cpu": 23.5,
      "mem_total": 8388608000,
      "mem_used": 4194304000,
      "mem_percent": 50.0,
      "swap_total": 2147483648,
      "swap_used": 0,
      "swap_percent": 0.0,
      "disk_total": 107374182400,
      "disk_used": 53687091200,
      "disk_percent": 50.0,
      "net_bytes_sent": 1234567,
      "net_bytes_recv": 7654321,
      "timestamp": 1740000000000
    },
    "version": "0.9.0"
  }
}
```

**최상위 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `host` | object | 호스트 시스템 정보 |
| `metrics` | object | 현재 시스템 메트릭 |
| `version` | string | SFPanel 버전 (예: "0.9.0"). `DashboardHandler.Version` 필드에서 제공 |
| `last_update` | object\|null | 패널이 마지막으로 한 자기 업데이트 `{from, to, at}`. 새 버전이 켜지지 않아 되돌려졌으면 `version`이 `from`과 같다 (v0.113.0+) |

**host 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `hostname` | string | 호스트명 |
| `os` | string | 운영체제 (예: "linux") |
| `platform` | string | 플랫폼 (예: "ubuntu") |
| `kernel` | string | 커널 버전 |
| `uptime` | number | 가동 시간 (초) |
| `num_cpu` | number | CPU 코어 수 |
| `platform_name` | string | 패널이 부르는 시스템 이름 (예: "Proxmox VE 9.2.3 (Debian 13)", "Ubuntu 24.04.3 LTS"). Proxmox VE의 `/etc/os-release`는 Debian의 것이라 `platform`만으로는 구분되지 않는다. 구버전 노드에는 없다 |
| `pve_version` | string | Proxmox VE 호스트일 때 pve-manager 버전 (예: "9.2.3"). 그 외에는 생략 |

**metrics 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `cpu` | number | CPU 사용률 (%) |
| `mem_total` | number | 전체 메모리 (bytes) |
| `mem_used` | number | 사용 중인 메모리 (bytes). ZFS 호스트에서는 ARC 중 줄어들 수 있는 부분(`size - c_min`, `/proc/spl/kstat/zfs/arcstats`)을 뺀 값 — 대시보드·히스토리·메모리 알림 규칙·클러스터 하트비트가 모두 이 값을 씁니다 |
| `mem_percent` | number | 메모리 사용률 (%), `mem_used` 기준 |
| `mem_arc` | number | 사용량에서 빼고 캐시로 친 ZFS ARC (bytes). ZFS가 없으면 생략 |
| `swap_total` | number | 전체 스왑 (bytes) |
| `swap_used` | number | 사용 중인 스왑 (bytes) |
| `swap_percent` | number | 스왑 사용률 (%) |
| `disk_total` | number | 전체 디스크 (bytes, 루트 파티션) |
| `disk_used` | number | 사용 중인 디스크 (bytes) |
| `disk_percent` | number | 디스크 사용률 (%) |
| `net_bytes_sent` | number | 누적 네트워크 송신 (bytes) — 장치가 있는 물리 인터페이스(`/sys/class/net/<if>/device`)만 합산. 브리지·tap·veth·본드 마스터는 빼고 본드 슬레이브는 셈. 물리 인터페이스가 없는 호스트(컨테이너)는 `lo` 외 전부 |
| `net_bytes_recv` | number | 누적 네트워크 수신 (bytes), 위와 같은 기준 |
| `timestamp` | number | 수집 시각 (Unix ms) |

---

### GET /api/v1/system/metrics-history
24시간 메트릭 히스토리 조회. 30초 간격으로 수집된 최대 2880개 데이터 포인트.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "time": 1740000000000,
      "cpu": 23.5,
      "mem_percent": 50.0
    }
  ]
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `time` | number | 수집 시각 (Unix ms) |
| `cpu` | number | CPU 사용률 (%) |
| `mem_percent` | number | 메모리 사용률 (%) |

---

### GET /api/v1/system/overview
대시보드 초기 로드용 **통합** 엔드포인트. 호스트 정보 + 현재 메트릭 + 메트릭 히스토리 + 패널 버전 + 업데이트 정보를 한 번에 반환하여 초기 요청 수를 줄인다. 서버는 host/metrics와 history를 병렬(goroutine 2개)로 수집하고, 한 소스가 실패해도 500 대신 해당 필드를 `null`로 둔 부분 응답을 돌려준다(WARN 로그만 남김).

- **인증 필요**: 예
- **쿼리 파라미터**: `range` — 히스토리 윈도우(예: `1h`/`4h`/`12h`/`24h`). 생략 시 기본 윈도우.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "host": { "hostname": "…", "os": "linux", "platform": "ubuntu", "platform_version": "26.04", "kernel": "…", "uptime": 0, "num_cpu": 4 },
    "metrics": { "cpu": 23.5, "mem_percent": 50.0, "disk_percent": 34.0, "…": "…" },
    "version": "0.16.1",
    "metrics_history": [ { "time": 1740000000000, "cpu": 23.5, "mem_percent": 50.0 } ],
    "update_info": { "latest_version": "0.16.2", "…": "…" },
    "stacks_path": "/opt/stacks"
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `host` | object\|null | 호스트 시스템 정보 (수집 실패 시 null) |
| `metrics` | object\|null | 현재 시스템 메트릭 (수집 실패 시 null) |
| `version` | string | 패널 버전 (`v` 접두사 제거됨) |
| `metrics_history` | array | 메트릭 히스토리 포인트 (`range` 윈도우) |
| `update_info` | object | 최신 버전/업데이트 가용 정보 (`latest_version` 등) |
| `stacks_path` | string | 이 노드의 `server.stacks_path`(컴포즈 스택과 앱스토어 설치가 들어가는 폴더). 끝의 `/`는 뺌. 이전 노드는 보내지 않으므로, 화면은 없으면 설정 이름(기본 `/opt/stacks`)으로 말함. Layout이 노드마다 이미 받아 페이지와 나누는 응답이라, 앱스토어 안내는 요청을 더하지 않고 읽음 |

---

### GET /api/v1/system/guests
이 노드의 Proxmox VE 가상 머신과 LXC 컨테이너 목록. 노드별 상태이므로 `?node=`로 대상 노드의 목록을 조회한다. 실행 현황 화면이 게스트를 보여 주고, `macs`를 각 노드의 `GET /network/interfaces` `mac_address`와 맞춰 어느 게스트가 클러스터의 어느 서버인지 가린다. 읽기만 하며 아무것도 쓰거나 시작·중지하지 않는다.

- **인증 필요**: 예
- **출처**: `pvesh get /cluster/resources --type vm --output-format json`(10초 제한) 중 `node`가 이 호스트의 Proxmox 노드 이름(`/etc/pve/local` 링크가 가리키는 `nodes/<이름>`, 읽을 수 없으면 짧은 호스트 이름)인 항목. 템플릿(`template: 1`)은 뺀다. MAC은 게스트 설정 파일 `/etc/pve/nodes/<노드>/qemu-server/<vmid>.conf`(VM), `/etc/pve/nodes/<노드>/lxc/<vmid>.conf`(LXC)의 `netN:` 줄에서 읽으며, 첫 `[섹션]`(스냅샷·보류 중 변경) 앞의 줄만 센다.

**Response (200):** `data`는 `vmid` 순으로 정렬된 배열. null이 아님.
```json
{
  "success": true,
  "data": [
    {
      "vmid": 100,
      "name": "app-one",
      "kind": "qemu",
      "status": "running",
      "cpus": 4,
      "mem": 1073741824,
      "maxmem": 4294967296,
      "uptime": 86400,
      "tags": ["web", "prod"],
      "macs": ["02:42:AC:11:00:02"]
    }
  ]
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `vmid` | number | Proxmox VMID |
| `name` | string | 게스트 이름. Proxmox가 아직 수치를 모르는 게스트는 빈 문자열일 수 있음 |
| `kind` | string | `qemu`(가상 머신) \| `lxc`(컨테이너) |
| `status` | string | Proxmox가 말하는 그대로: `running`, `stopped`, `paused`, `unknown` … |
| `cpus` | number | Proxmox의 `maxcpu`. 개수가 아니라 수: 컨테이너의 `cpulimit`은 소수일 수 있음 |
| `mem` / `maxmem` | number | 사용 중 / 할당 메모리 (바이트) |
| `uptime` | number | 가동 시간 (초). 멈춘 게스트는 0 |
| `tags` | string[] | Proxmox 태그. `;`(이전 버전은 `,`나 공백)로 나눈 값, 빈 값 제외 |
| `macs` | string[] | NIC MAC 주소. 대문자, `net0`부터 NIC 번호 순, 중복 없음. 설정을 읽을 수 없거나 NIC가 없으면 `[]` |

**세 가지 응답:**
- **Proxmox VE 호스트가 아님**(대부분의 노드): `200`, `data: []`. `pvesh`는 실행하지 않는다.
- **Proxmox VE 호스트**: `200`, 위 배열. 게스트가 없으면 `[]`.
- **Proxmox VE 호스트에서 `pvesh`가 없거나 실패·시간 초과, 또는 출력이 목록이 아님**: `500` `PVE_GUESTS_ERROR`. `message`는 `pvesh failed: …` 또는 `cannot read pvesh output: …`(도구 출력은 `SanitizeOutput`을 거침). 빈 목록이 아니므로 화면은 "게스트 없음"과 "불러오지 못함"을 구별할 수 있다.

이 경로가 없는 이전 버전 노드는 `404`로 답한다.

---

### GET /api/v1/system/attention

이 서버에서 확인할 것. 매니저와 에이전트 모두 **자기 것만** 답하고, 홈과 알림을 보내는 리더가 서버마다 `?node=`로 묻습니다. 답은 10초 동안 다시 쓰고, 여럿이 동시에 물어도 한 번만 계산합니다. 원천은 나란히 읽고 모두 합해 4초까지 기다립니다. 접근 로그에는 남지 않습니다.

```json
{
  "now": "2026-12-25T03:00:00Z",
  "problems": [{ "id": "…", "kind": "container_failed", "subject": "web", "since": "…", "level": "problem", "data": { "container": "<id>", "code": 137 } }],
  "suggestions": [{ "id": "…", "kind": "no_backup", "subject": "", "since": "…", "level": "notice", "data": {} }],
  "dismissed": [],
  "sessions": [],
  "working": 0,
  "guessing": 0,
  "muted": [],
  "disk": { "mount": "/", "percent": 41 },
  "unread": []
}
```

| 원천 (`unread`의 이름) | 무엇이 항목이 되나 |
|---|---|
| `containers` | 0이 아닌 코드로 끝났거나 시작하지 못했거나 `dead`(`container_failed`), 되풀이해서 죽음(`container_restarting`), 상태 검사 실패(`container_unhealthy`). 멈추라고 한 것은 세지 않습니다. 손으로 한 번 띄운 것은 `level: "notice"`. `docker.observability.enabled: false`이면 종료 기록이 없어 되풀이는 알 수 없고, 이때 `unread`에 넣지 않습니다. Docker가 없는 서버는 항목도 `unread`도 없습니다 |
| `services` | `failed`이거나 되풀이해서 죽는 systemd 서비스. 부팅 때 켜지는 것(`enabled`)과 `/etc/systemd/system`에 있는 것만. 재시작 횟수가 늘어난 때를 1분마다 적어 판정하므로 패널이 막 떴을 때는 되풀이를 모릅니다 |
| `filesystems` | 로컬 파일시스템과 ZFS 풀(`zpool`의 사용률)마다 85%부터 `notice`, 90%부터 `problem`. 한번 `problem`이 되면 85% 밑으로 내려가야 `notice`로 돌아갑니다. `ONLINE`이 아닌 풀은 `raid_degraded`. `/etc/fstab`의 네트워크 드라이브가 마운트되지 않았거나(`unmounted`) 3초 안에 답하지 않으면(`silent`) `share_down`; `noauto`와 `x-systemd.automount`는 제외 |
| `raid` | `/proc/mdstat`에서 디스크가 빠졌거나 `inactive`인 배열 |
| `backup` | 예약 백업의 마지막 실행이 실패(`backup_failed`), 예약이 꺼짐(`no_backup`, 제안) |
| `certificate` | 패널이 지금 내주는 인증서가 14일 안에 끝남. 파일에 더 새 것이 있으면 `data.restart_panel` |
| `updates` | 밀린 업데이트 수(`data.count`, `data.security`)와 `/var/run/reboot-required`(둘 다 제안). 아직 세지 못했으면 0이 아니라 `unread`입니다 |
| `sessions` | 답을 기다리거나 끝난 AI 세션 |

이름 없는 원천: 공인 IPv4가 붙은 서버에서 꺼진 ufw(`firewall_off`), 그리고 매니저만 `no_2fa` · `no_alerts` · `alerts_failing`.

- 컨테이너 항목의 `data.stack`은 그 컨테이너가 속한 compose 프로젝트입니다. 화면은 한 스택의 문제 컨테이너가 둘 이상이면 한 줄로 보이고, 치워 두기도 함께 합니다.
- `since`는 처음 볼 때 적고 이어지는 동안 바뀌지 않습니다(`attention_items`, db-schema). 디스크처럼 시작한 때를 알 수 없는 것은 처음 본 때입니다. 패널은 뜬 지 1분 뒤와 그 뒤 5분마다 스스로도 봅니다.
- `id`는 종류·대상·`since`로 만들므로 같은 일은 같은 `id`이고, 다시 일어나면 새 `id`입니다.
- `stale: true`는 패널이 처음 봤을 때 이미 하루가 넘은 일이라는 뜻이고, 알림을 보내지 않습니다.
- 원천을 읽지 못하면 그 이름이 `unread`에 들어가고, 마지막으로 읽은 항목이 그대로 남습니다.
- 오류 문장, 로그, 백업 실패 이유 같은 글은 어디에도 싣지 않습니다.

### POST /api/v1/system/attention/dismiss

**Body** `{ "id": "…", "always": false }` — 항목을 치워 둡니다. 다시 일어나면(더 늦게 또 끝남, 디스크가 90%를 넘거나 치운 때보다 5%p 오르거나 99%가 됨) 새 항목으로 돌아옵니다. `always: true`이면 `muted`에 들어가 다시 일어나도 나오지 않습니다. 답은 고친 뒤의 `GET` 응답과 같습니다.

치워 둔 컨테이너는 `GET /docker/containers`와 스택 서비스 목록의 행에 `dismissed: true`가 붙고, 화면은 그것을 빨갛게 그리지 않습니다.

**오류**: `INVALID_BODY` (400), `ATTENTION_ITEM_GONE` (409 — 끝났거나 새로 일어난 일)

### POST /api/v1/system/attention/restore

**Body** 치워 둔 것은 `{ "id": "…" }`, 계속 숨긴 것은 `{ "kind": "…", "subject": "…" }`. 답과 오류는 위와 같습니다.

### GET /api/v1/system/portmap
호스트 포트별로 UFW 규칙 + Docker DNAT 컨테이너 + 호스트 프로세스를 통합한 포트 맵 (`ufw status numbered` + Docker DNAT + `ss -tlnp/-ulnp` 집계).

- **인증 필요**: 예

**Response (200):** `data`는 `PortMapRow` 배열:

| 필드 | 타입 | 설명 |
|------|------|------|
| `port` | number | 호스트 포트 |
| `proto` | string | `tcp` \| `udp` |
| `state` | string | `listening` \| `bound` |
| `firewall` | object\|null | `{action, scope, rule_id, source:"ufw"}` (UFW 규칙) |
| `containers` | array | `{id, name, stack}` (해당 포트를 발행한 컨테이너) |
| `process` | object\|null | `{pid, name}` (리스닝 호스트 프로세스) |
| `addresses` | string[] | 이 포트·프로토콜이 열린 지역 주소: `ss`가 본 듣는 주소(포트·대괄호·`%영역`을 뗀 것)와 Docker 바인딩의 호스트 IP를 합쳐 중복 없이 문자열 순으로 정렬. `0.0.0.0`·`::`·`*`는 모든 주소, `127.0.0.1`·`::1`은 이 호스트만. null이 아님 — 어느 쪽도 주소를 말하지 않으면 `[]`. 이 필드가 없는 이전 노드도 있다 |
| `reach` | string | 이 서버의 규칙으로 본 접속 범위 (v0.112.0+): `anyone` \| `only`(`reach_from`에서만) \| `blocked` \| `local`(루프백만) \| `unknown`(읽지 못했거나 Proxmox VE 방화벽). 프로그램의 포트는 ufw 규칙을 순서대로, 컨테이너가 연 포트는 DOCKER-USER 규칙을 본다. 앞단의 공유기나 iptables에 직접 쓴 규칙은 보지 않는다 |
| `reach_from` | string[]? | `only`일 때 출발지 주소와 인터페이스 이름 |

`ss`가 실패하면 500 `SS_ERROR` (컨테이너 포트만 담긴 목록을 주지 않는다, v0.112.0+).

---

### GET /api/v1/system/tls
패널이 브라우저에 제시하는 인증서의 상태. 노드별 상태이므로 `?node=`로 대상 노드의 값을 조회합니다 — 노드마다 자체 CA를 운영합니다.

- **인증 필요**: 예

**Response (200):**

| 필드 | 타입 | 설명 |
|------|------|------|
| `enabled` | boolean | `server.tls.enabled` 여부. false면 나머지 필드 없음 |
| `managed` | boolean | 패널이 직접 CA를 운영하는지. 운영자가 인증서를 제공한 경우 false이며 CA 다운로드 불가 |
| `ca_not_after` | string | CA 만료 시각 (10년) |
| `ca_fingerprint` | string | CA SHA-256 지문 (콜론 구분 대문자 hex) — 기기에 설치한 것과 대조용 |
| `ca_subject` | string | CA CommonName |
| `fingerprint` | string | 이 서버가 보내는 인증서의 SHA-256 지문(같은 모양) — SFPanel 앱이 처음 연결할 때 보여 주는 값과 대조용. 이 필드보다 낮은 버전에는 없음 |
| `not_after` | string | 서버 인증서 만료 시각 (1년) |
| `dns_names` | string[] | 인증서 DNS SAN |
| `ip_addresses` | string[] | 인증서 IP SAN |
| `days_until_renew` | number | 자동 갱신까지 남은 일수. 0 이하이면 다음 재시작에 갱신 |

### GET /api/v1/system/tls/ca.crt
로컬 CA **인증서**를 PEM으로 내려받습니다. 기기에 한 번 설치하면 브라우저 경고가 사라집니다.

- **인증 필요**: 예
- **Content-Type**: `application/x-x509-ca-cert`
- **Content-Disposition**: `attachment; filename=sfpanel-ca-<hostname>.crt`
- `managed`가 false이거나 TLS가 꺼져 있으면 **404 `TLS_DISABLED`**

> 인증서만 반환합니다. CA 개인키와 서버 개인키는 어떤 라우트로도 노출되지 않습니다.

---

## 프로세스 API (`/api/v1/system/processes`)

### GET /api/v1/system/processes
CPU 사용률 기준 상위 10개 프로세스 (대시보드용).

- **인증 필요**: 예

> `cpu` 값의 측정 구간은 아래 `GET /system/processes/list` 절의 **`cpu` 측정 구간** 설명을 참고하세요. 두 엔드포인트는 같은 수집 결과(3초 캐시)를 공유합니다.

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "pid": 1234,
      "name": "node",
      "cpu": 45.2,
      "memory": 12.3,
      "status": "S",
      "user": "root",
      "command": "/usr/bin/node server.js"
    }
  ]
}
```

---

### GET /api/v1/system/processes/list
전체 프로세스 목록 조회 (검색/정렬 지원).

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 설명 |
|----------|------|------|------|
| `q` | string | 아니오 | 검색어 (이름, 명령어, 사용자, PID 매칭) |
| `sort` | string | 아니오 | 정렬 기준: `cpu` (기본값), `memory`, `pid`, `name` |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "processes": [
      {
        "pid": 1234,
        "name": "node",
        "cpu": 45.2,
        "memory": 12.3,
        "status": "S",
        "user": "root",
        "command": "/usr/bin/node server.js"
      }
    ],
    "total": 150
  }
}
```

**프로세스 객체 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `pid` | number | 프로세스 ID |
| `ppid` | number | 부모 프로세스 ID (트리 뷰 구성용, v0.20.0+) |
| `name` | string | 프로세스 이름 |
| `cpu` | number | CPU 사용률 (%) |
| `memory` | number | 메모리 사용률 (%) |
| `rss` | number | 절대 상주 메모리 (bytes, v0.20.0+) |
| `nice` | number | nice 값, −20…19 (스케줄링 우선순위이자 renice가 받는 값, v0.20.0+) |
| `status` | string | 프로세스 상태 코드 (예: "S", "R", "Z") |
| `user` | string | 소유 사용자 |
| `command` | string | 전체 명령줄 |
| `vmid` | number | Proxmox VM의 QEMU 프로세스일 때 그 VMID (cgroup이 `/qemu.slice/<vmid>.scope`). 아니면 생략 |
| `protected` | boolean | Proxmox 노드가 잃으면 안 되는 유닛의 프로세스(watchdog-mux, corosync, pmxcfs, pve-ha-lrm/crm)일 때 `true`. 아니면 생략 |

> `service`는 프로세스가 속한 systemd 유닛, `container`는 컨테이너 ID다(cgroup에서 읽고, 어느 쪽도 아니면 생략, v0.113.0+).

> `ppid`/`rss`/`nice`는 `GET /system/processes`(상위 10)와 `GET /system/processes/list` 양쪽 응답에 포함됩니다. 프론트엔드는 `ppid`로 트리 뷰(순환 가드 포함)를 구성합니다.

**`cpu` 측정 구간**

`cpu`는 **직전 수집 시점부터 이번 수집까지의 구간 평균**(1코어 = 100%)입니다. 프로세스 생애 전체 평균도, 한 요청 안에서 200 ms 동안 재는 값도 아닙니다.

- 정상 동작 시 측정 창은 수집 간격 — 응답 캐시 3초, 페이지 폴링 10~15초(대시보드 10초, 프로세스 페이지 15초) — 이므로 `top`이 보여주는 값과 비슷한 단위입니다. 밀리초 창에서는 그 순간 깨어 있던 프로세스가 수십 %로 보이고, 목록을 만드느라 항상 깨어 있는 패널 자신이 늘 1위가 됩니다(실측: 패널 표시 42% vs 15초 직접 측정 0.4%).
- 비교할 직전 스냅샷이 없을 때(재시작 후 첫 수집, 또는 직전 스냅샷이 90초보다 오래됐거나 1초보다 최근일 때)만 **1초** 동안 표본을 채취합니다. 그 수집 한 번만 약 1초 느리고, 이후 수집은 대기 없이 즉시 응답합니다.
- 직전 스냅샷에 없던 PID(그 사이 새로 뜬 프로세스)는 비교 구간이 없으므로 다음 수집 전까지 `0`으로 보고됩니다. 생애 평균을 대신 넣지 않습니다.

---

### POST /api/v1/system/processes/:pid/kill
프로세스에 시그널 전송.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `pid` | 대상 프로세스 ID |

**Request Body:**
```json
{
  "signal": "TERM"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `signal` | string | 아니오 | 시그널 이름/번호. 기본값 `"TERM"`. 허용: `TERM`/`15`, `KILL`/`9`, `HUP`/`1`, `INT`/`2`, `STOP`/`19`(일시정지), `CONT`/`18`(재개) (STOP/CONT는 v0.20.0+) |

> 보호 PID(init, kthreadd, sfpanel 자신)와 패널이 스폰한 자식 프로세스(pgid 매칭)는 시그널 전송이 거부됩니다(403, `PROCESS_ESSENTIAL`). 계정의 터미널 세션을 모두 담고 있는 tmux 서버(`sfpanel-ai-<uid>.service`의 `tmux: server`)도 거부합니다(403, `PROCESS_HOLDS_SESSIONS`; 목록에는 `holds_sessions: true`). 세션 안에서 도는 프로그램은 평소처럼 종료할 수 있습니다.
>
> `CONT` 외의 시그널은 대상의 `/proc/<pid>/cgroup`을 그 자리에서 읽어 한 번 더 거릅니다. VM의 QEMU 프로세스(`/qemu.slice/<vmid>.scope`)에 TERM을 보내면 VM 전원을 뽑는 것과 같으므로 409 `PROCESS_IS_GUEST`(`details.vmid`), Proxmox VE에서 watchdog-mux·corosync·pve-cluster(pmxcfs)·pve-ha-lrm·pve-ha-crm 유닛의 프로세스는 노드가 리셋되거나 클러스터에서 빠지므로 403 `PROCESS_PROTECTED`(`details.name`)입니다. LXC 컨테이너 안의 프로세스(`/lxc/<id>/…`)는 막지 않습니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Signal TERM sent to process 1234",
    "pid": 1234,
    "signal": "TERM"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_PID` | 400 | 유효하지 않은 PID 형식 |
| `INVALID_SIGNAL` | 400 | 지원하지 않는 시그널 |
| `PROCESS_NOT_FOUND` | 404 | 프로세스를 찾을 수 없음 |
| `PROCESS_IS_GUEST` | 409 | VM의 QEMU 프로세스 (`details.vmid`) — `qm shutdown <vmid>`로 끌 것 |
| `PROCESS_PROTECTED` | 403 | Proxmox 노드에 필수인 프로세스 (`details.name`) |
| `PROCESS_HOLDS_SESSIONS` | 403 | 계정의 터미널 세션을 모두 담고 있는 tmux 서버 |
| `PROCESS_ESSENTIAL` | 403 | init·kthreadd·패널 자신·패널이 띄운 프로그램 |
| `PROCESS_ERROR` | 500 | cgroup을 읽지 못해 무엇인지 알 수 없음 (시그널 미전송) |
| `KILL_FAILED` | 500 | 시그널 전송 실패 |

---

### POST /api/v1/system/processes/:pid/renice
프로세스의 스케줄링 우선순위(nice 값) 변경 (v0.20.0+).

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `pid` | 대상 프로세스 ID |

**Request Body:**
```json
{
  "nice": 10
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `nice` | number | 예 | nice 값. `-20`(최고 우선순위) ~ `19`(최저)로 클램프 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Process 1234 reniced to 10",
    "pid": 1234,
    "nice": 10
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_PID` | 400 | 유효하지 않은 PID |
| `PROCESS_ESSENTIAL` | 403 | 보호 PID/패널 자식 프로세스 |
| `INVALID_BODY` | 400 | nice 값 누락 |
| `INVALID_VALUE` | 400 | nice가 −20..19 범위 밖 |
| `PROCESS_NOT_FOUND` | 404 | 프로세스 없음 |
| `INTERNAL_ERROR` | 500 | setpriority 실패 |

> kill과 동일한 보호 가드 적용 — 보호 PID(init/kthreadd/sfpanel)와 패널이 스폰한 자식 프로세스의 renice는 거부됩니다.

---

## 서비스 API (`/api/v1/system/services`)

### GET /api/v1/system/services
systemd 서비스 목록. `systemctl`이 없으면 빈 목록(200)입니다. 각 서비스 객체는 `name`, `description`, `load_state`, `active_state`, `sub_state`, `enabled`와 다음 필드를 가집니다.

| 필드 | 타입 | 설명 |
|------|------|------|
| `protection` | object | 이 호스트에서 `stop`/`restart`/`disable` 각각을 어떻게 다루는지: `"refuse"`(패널에서 하지 않음) 또는 `"confirm"`(유닛 이름을 입력해야 함). 평범한 유닛은 필드 자체가 없습니다 |

### POST /api/v1/system/services/:name/{start,stop,restart,enable,disable}
`stop`/`restart`/`disable`은 플랫폼별 정책(`internal/common/sysguard/hostunits.go`)을 거칩니다.

| 대상 | refuse (403 `SERVICE_PROTECTED`) | confirm (409 `SERVICE_CONFIRM_REQUIRED`) |
|------|------|------|
| sfpanel / dbus / systemd-journald | stop, restart, disable | — |
| `sfpanel-ai-<uid>.service` (계정의 터미널 세션 전부) | stop, restart, disable (403 `SERVICE_HOLDS_SESSIONS`) | — |
| `networking.service` (ifupdown/ifupdown2 호스트) | stop, restart, disable (`details.hint` = `ifreload -a`) | — |
| ssh / sshd (모든 호스트) | — | stop, disable |
| Proxmox VE: pve-cluster, corosync | stop, disable | restart |
| Proxmox VE: watchdog-mux | stop, restart, disable | — |
| Proxmox VE: pve-firewall, proxmox-firewall | stop, disable | — |
| Proxmox VE: pve-guests | disable | — |
| Proxmox VE: pveproxy, pvedaemon, pvestatd, pvescheduler, pve-ha-lrm, pve-ha-crm, spiceproxy, qmeventd, lxcfs, lxc | — | stop, restart, disable |

- confirm 단계는 요청에 `?confirm=<유닛 이름>`(예: `?confirm=pveproxy.service`)이 정확히 붙어 있어야 실행됩니다. 없거나 다르면 409와 `details.unit`.
- refuse 응답의 `details`: `unit`, `hint`(안전한 대안 명령, 없으면 빈 문자열).

---

## 파일 관리 API (`/api/v1/files`)

### GET /api/v1/files
디렉토리 내용 목록 조회.

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 기본값 | 설명 |
|----------|------|------|--------|------|
| `path` | string | 아니오 | `"/"` | 대상 디렉토리의 절대 경로 |

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "name": "etc",
      "path": "/etc",
      "size": 4096,
      "mode": "drwxr-xr-x",
      "kind": "dir",
      "owner": { "uid": 0, "gid": 0, "user": "root", "group": "root" },
      "modTime": "2026-01-15T10:30:00Z",
      "isDir": true
    },
    {
      "name": "config.yaml",
      "path": "/etc/config.yaml",
      "size": 1024,
      "mode": "-rw-r--r--",
      "modTime": "2026-01-15T10:30:00Z",
      "isDir": false
    }
  ]
}
```

정렬 순서: 디렉토리 우선, 이름 알파벳순 (대소문자 무시).

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_PATH` | 400 | 절대 경로가 아니거나 `..` 포함 |
| `NOT_FOUND` | 404 | 디렉토리 없음 |
| `PERMISSION_DENIED` | 403 | 권한 부족 |

---

### GET /api/v1/files/read
파일 텍스트 내용 읽기 (최대 5 MB).

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 설명 |
|----------|------|------|------|
| `path` | string | 예 | 파일의 절대 경로 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "content": "파일 내용...",
    "size": 1024
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_PATH` | 400 | 경로 유효성 검증 실패 |
| `IS_DIRECTORY` | 400 | 경로가 디렉토리 |
| `FILE_TOO_LARGE` | 400 | 파일 크기가 5 MB 초과 |
| `NOT_FOUND` | 404 | 파일 없음 |
| `PERMISSION_DENIED` | 403 | 권한 부족 |

---

### POST /api/v1/files/write
파일 작성/덮어쓰기. 상위 디렉토리가 없으면 자동 생성. 이미 있던 파일은 소유자와 권한을 그대로 유지하고, 이전 내용은 같은 폴더의 `.<이름>.sfpanel.bak`에 남깁니다 — 폴더 안의 파일을 모두 읽는 프로그램(`interfaces.d`, `sites-enabled`)이 설정으로 읽지 않게 숨김 이름을 씁니다.

- **인증 필요**: 예

**Request Body:**
```json
{
  "path": "/etc/example.conf",
  "content": "파일 내용..."
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "file written",
    "path": "/etc/example.conf"
  }
}
```

응답의 `modTime`은 저장된 파일의 수정 시각으로, 이어서 저장할 때 `expect_mod_time`으로 씁니다.

---

### POST /api/v1/files/mkdir
디렉토리 생성 (부모 디렉토리 포함 재귀 생성).

- **인증 필요**: 예

**Request Body:**
```json
{
  "path": "/opt/myapp/data"
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "directory created",
    "path": "/opt/myapp/data"
  }
}
```

---

### DELETE /api/v1/files
파일 또는 디렉토리 삭제 (디렉토리는 재귀 삭제).

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 설명 |
|----------|------|------|------|
| `path` | string | 예 | 삭제 대상 절대 경로 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "path deleted",
    "path": "/tmp/old-file"
  }
}
```

**보호 경로 (삭제 불가):**
`/`, `/etc`, `/usr`, `/bin`, `/sbin`, `/var`, `/boot`, `/proc`, `/sys`, `/dev`

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `CRITICAL_PATH` | 403 | 보호된 시스템 경로 |
| `NOT_FOUND` | 404 | 경로 없음 |

---

> **삭제는 휴지통을 거칩니다.** `DELETE /api/v1/files`는 항목을 `/var/lib/sfpanel/trash`로 옮기고 7일간 보관합니다. 응답의 `trashed`가 실제로 휴지통에 들어갔는지 알려줍니다 — 다른 파일시스템의 항목은 `rename`으로 옮길 수 없어 영구 삭제로 떨어집니다(되돌릴 수 없다는 이유로 삭제를 거부하는 것보다 나은 선택). `?permanent=true`로 휴지통을 건너뜁니다.
>
> 시스템이 즉시 멈추는 디렉터리(`/bin` `/sbin` `/lib` `/lib64` `/boot` `/proc` `/sys` `/dev` `/run` `/usr`, `/`)는 **정확히 일치할 때만** 거부합니다. 보안 통제가 아니라 오조작 방지입니다 — 같은 패널이 옆 탭에서 root 터미널을 제공합니다.

### POST /api/v1/files/rename
파일 또는 디렉토리 이름 변경/이동.

- **인증 필요**: 예

**Request Body:**
```json
{
  "old_path": "/tmp/old-name",
  "new_path": "/tmp/new-name"
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "path renamed",
    "old_path": "/tmp/old-name",
    "new_path": "/tmp/new-name"
  }
}
```

---

### POST /api/v1/files/copy
파일 또는 디렉토리 트리 복사 (v0.21.0+). 기존 대상 덮어쓰기 거부, 자기 자신 하위로의 복사 거부, 비정규 파일(심볼릭 링크 등) 건너뜀.

- **인증 필요**: 예

**Request Body:**
```json
{
  "src": "/opt/src",
  "dst": "/opt/dst"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `src` | string | 예 | 원본 절대 경로 |
| `dst` | string | 예 | 대상 절대 경로 (존재해서는 안 됨) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "path copied",
    "src": "/opt/src",
    "dst": "/opt/dst"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_PATH` | 400 | src/dst 경로 유효성 검증 실패 |
| `CRITICAL_PATH` | 403 | dst가 보호된 시스템 경로 |
| `INVALID_REQUEST` | 400 | 디렉토리를 자기 하위로 복사 |
| `NOT_FOUND` | 404 | 원본 없음 |
| `CONFLICT` | 409 | 대상이 이미 존재 |
| `PERMISSION_DENIED` | 403 | 권한 부족 |

---

### GET /api/v1/files/search
현재 디렉토리 하위에서 이름에 검색어가 포함된 항목을 재귀 검색 (대소문자 무시, v0.21.0+). 결과 수 상한(최대 1000)과 wall-clock 데드라인(10초)으로 제한되며, 잘림 여부를 응답에 표시.

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 기본값 | 설명 |
|`timed_out`이 `true`이면 10초 안에 다 훑지 못한 것입니다. 위에서 시작한 검색은 `/proc`·`/sys`·`/dev`를 건너뛰고, 목록과 마찬가지로 읽기 보호된 파일은 나오지 않습니다. 항목의 모양은 목록과 같습니다. 파일로 이어지는 링크에는 그 파일의 절대 경로 `linkPath`가 있습니다.

----------|------|------|--------|------|
| `path` | string | 예 | - | 검색 루트 디렉토리 절대 경로 |
| `q` | string | 예 | - | 검색어 (부분 일치) |
| `limit` | number | 아니오 | `200` | 결과 상한 (최대 1000) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "results": [
      {
        "name": "config.yaml",
        "path": "/opt/app/config.yaml",
        "size": 1024,
        "mode": "-rw-r--r--",
        "modTime": "2026-01-15T10:30:00Z",
        "isDir": false
      }
    ],
    "count": 1,
    "truncated": false
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `results` | array | 매칭된 항목 (`FileEntry` 형식, 디렉토리 목록과 동일) |
| `count` | number | 반환된 결과 수 |
| `truncated` | boolean | 상한/데드라인에 도달해 결과가 잘렸는지 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_PATH` | 400 | 경로 유효성 검증 실패 |
| `INVALID_REQUEST` | 400 | 검색어 누락 또는 검색 경로가 디렉토리가 아님 |
| `NOT_FOUND` | 404 | 경로 없음 |
| `PERMISSION_DENIED` | 403 | 권한 부족 |

---

### GET /api/v1/files/download
파일 다운로드 (바이너리 첨부).

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 설명 |
|----------|------|------|------|
| `path` | string | 예 | 파일의 절대 경로 |

**Response:** 파일 바이너리 데이터 (`Content-Disposition: attachment`). 표준 JSON 응답이 아닌 파일 다운로드.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `IS_DIRECTORY` | 400 | 디렉토리는 다운로드 불가 |
| `NOT_FOUND` | 404 | 파일 없음 |

---

### GET /api/v1/files/thumbnail
이미지 축소본 (JPEG 바이너리). 파일 관리자 그리드 뷰가 사용합니다. (v0.66.0+)

- **인증 필요**: 예 — `<img>`는 헤더를 붙일 수 없으므로 `?token=` 쿼리 토큰도 허용됩니다.

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 설명 |
|----------|------|------|------|
| `path` | string | 예 | 이미지의 절대 경로 |
| `size` | int | 아니오 | 정사각 박스 한 변(기본 192, 최대 512). 종횡비는 유지되고 원본보다 커지지 않습니다 |

**Response:** JPEG 바이너리 + `Cache-Control: private, max-age=86400`. 캐시 키가 경로·mtime·크기를 모두 포함하므로 한 URL의 내용은 절대 바뀌지 않습니다 — 파일이 수정되면 URL 자체가 달라집니다.

지원 포맷은 JPEG · PNG · GIF. WebP/AVIF는 표준 라이브러리가 디코딩하지 못해 의도적으로 빠져 있고, UI는 아이콘으로 대체합니다.

**디코딩 상한.** 바이트 상한(25 MB)과 픽셀 상한(8천만)은 서로 다른 것을 막습니다. 20 MB JPEG이 20000×20000이면 디코딩 후 RGBA로 1.6 GB이므로, 헤더만 먼저 파싱해 **선언된 크기로 거부**합니다 — 픽셀을 한 줄도 할당하기 전에.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_PATH` | 400 | 경로가 유효하지 않거나 일반 파일이 아님 |
| `FILE_TOO_LARGE` | 400 | 원본이 25 MB 초과 |
| `FILE_ERROR` | 400 | 픽셀 상한 초과 · 디코딩 실패 |
| `READ_PROTECTED` | 403 | 읽기 보호 경로 |
| `PERMISSION_DENIED` | 403 | 파일을 읽을 권한 없음 |
| `NOT_FOUND` | 404 | 파일 없음 |
| `UNSUPPORTED_FORMAT` | 415 | 썸네일을 만들 수 없는 포맷 |

---

### POST /api/v1/files/upload
파일 업로드. 최대 크기는 `max_upload_size`(기본 1024 MB). multipart/form-data 사용.

- **인증 필요**: 예
- **Content-Type**: `multipart/form-data`

**Form Fields:**
| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `file` | File | 예 | 업로드할 파일 |
| `path` | string | 예 | 저장할 디렉토리의 절대 경로 |
| `overwrite` | string | 아니오 | `true`면 같은 이름의 파일을 덮어씀 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "file uploaded",
    "path": "/opt/uploads/example.txt",
    "filename": "example.txt",
    "size": 2048
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FILE` | 400 | 'file' 필드에 파일 없음 |
| `INVALID_FILENAME` | 400 | 유효하지 않은 파일명 |
| `DESTINATION_EXISTS` | 409 | 같은 이름의 파일이 이미 있고 `overwrite`가 `true`가 아님 |
| `FILE_TOO_LARGE` | 413 | 본문(multipart 틀 포함)이 `max_upload_size`를 넘음 ("File exceeds the upload limit of N MB", `details.limit_mb` = 거절한 한도 N) |

---

### POST /api/v1/files/chmod
권한 비트 변경.

- **인증 필요**: 예
- **Body**: `{ "path": "/opt/stacks/app/run.sh", "mode": "0755", "recursive": false }`

`mode`는 3~4자리 8진수만 받습니다. **setuid·setgid·sticky는 거부**합니다 — 텍스트 필드에 네 자리를 쳐서 setuid를 켜는 건 파일 관리자가 제공할 동작이 아닙니다.

**심볼릭 링크는 거부**합니다(400 `INVALID_PATH`). chmod는 링크를 따라가므로, 링크 행에서 실행하면 사용자가 지목하지 않은 파일의 권한이 바뀝니다. 리눅스는 링크 자체에 권한을 저장하지 않고 `lchmod`도 없습니다.

`recursive`는 트리를 순회하되 **심볼릭 링크는 건너뜁니다** — 트리에 심어진 링크가 chmod를 트리 밖으로 유도하지 못하게.

### POST /api/v1/files/chown
소유자·그룹 변경.

- **인증 필요**: 예
- **Body**: `{ "path": "/srv/data", "user": "www-data", "group": "www-data", "recursive": true }`

이름과 **숫자 id를 모두** 받습니다. 문제를 일으킨 컨테이너 uid는 대개 passwd 항목이 없는 쪽이라, 이름으로는 지정할 수 없습니다. 빈 필드는 "그대로 두기"(`chown`의 `-1`)입니다. 링크를 따라가지 않도록 `lchown`을 씁니다.

### POST /api/v1/files/archive
선택 항목을 `.tar.gz` 또는 `.zip`으로 묶습니다.

- **인증 필요**: 예
- **Body**: `{ "paths": ["/opt/stacks/app"], "dest": "/opt/backups/app.tar.gz", "format": "tar.gz" }`
- 목적지가 이미 있으면 **409 `DESTINATION_EXISTS`**

임시 이름으로 쓴 뒤 성공 시 rename합니다 — 반쯤 쓰인 아카이브가 최종 이름으로 남으면 **완성된 백업처럼 보이는** 최악의 실패가 됩니다. tar는 심볼릭 링크를 따라가지 않고 링크로 저장하며, zip은 이식 가능한 표현이 없어 건너뜁니다.

### POST /api/v1/files/extract
`.tar` / `.tar.gz` / `.tgz` / `.zip`을 지정한 디렉터리에 풉니다.

- **인증 필요**: 예
- **Body**: `{ "path": "/opt/backups/app.tar.gz", "dest": "/opt/restore", "overwrite": false }`
- 아카이브의 파일과 이름이 같은 것이 목적지에 이미 있으면 **409 `DESTINATION_EXISTS`** — `details.count`는 그 수, `details.names`는 앞의 셋(줄바꿈으로 구분, 아카이브 안의 이름). 아직 아무것도 쓰지 않은 상태입니다. `overwrite: true`면 바꿉니다: 있던 것은 지우고 새로 쓰며 휴지통에도 남지 않습니다
- **Response (200)**: `{ "dest": "/opt/restore", "entries": 12, "skipped": 1 }` — `entries`는 실제로 만든 항목, `skipped`는 아래 이유로 만들지 않은 링크·장치 수

**보안상 세 겹의 방어가 있습니다.** 압축 해제는 이 모듈에서 가장 위험한 방향입니다.

1. **항목 경로 봉쇄** — `../../etc/cron.d/x` 같은 이름은 거부합니다. 구분자를 붙여 비교하므로 `dest-evil`이 `dest`의 자식으로 통과하지 못합니다. 절대 경로 항목명은 거부가 아니라 **목적지 안으로 가둡니다**(GNU tar이 선행 `/`를 떼는 것과 동일).
2. **링크 항목 거부** — 심볼릭·하드 링크를 만들지 않습니다. 만들면 `evil -> /etc/sfpanel` + `evil/config.yaml` 두 항목으로 봉쇄 검사를 통과한 채 밖에 쓸 수 있습니다. 디렉터리 체인도 한 단계씩 `lstat`하며 만들어, **이미 존재하던** 링크를 통과하지 않습니다. 리프는 `unlink` 후 `O_NOFOLLOW`로 엽니다.
3. **팽창 상한** — 전체 4GB, 항목 20 000개. zip bomb은 수 KB가 수 GB로 펼쳐집니다. 항목별이 아니라 **누적** 예산이라 쪼개서 우회할 수 없습니다.

장치 노드·FIFO·소켓은 건너뜁니다.

### GET /api/v1/files/trash
휴지통 목록(최신순).

- **인증 필요**: 예

**Response (200):** `{ "entries": [...], "retentionDays": 7 }`

각 항목은 `id`, `originalPath`, `name`, `deletedAt`, `size`, `isDir`. `originalPath`가 복원을 의미 있게 만드는 유일한 정보입니다.

### POST /api/v1/files/trash/restore
휴지통 항목을 원래 자리로 되돌립니다.

- **인증 필요**: 예
- **Body**: `{ "id": "<trash-id>", "to": "/optional/override" }`
- 원래 경로에 이미 무언가 있으면 **409 `DESTINATION_EXISTS`** — 더 새 파일을 덮어써서 옛 파일을 되살리는 건 요청한 것의 반대입니다.

`id`에 경로 구분자가 있으면 거부합니다. id는 휴지통 디렉터리 안의 한 파일만 가리켜야 합니다.

### DELETE /api/v1/files/trash
`?id=` 로 한 항목을, 생략하면 전체를 영구 삭제합니다.

- **인증 필요**: 예

---

## 네트워크 공유 API (`/api/v1/disks/network-shares`)

SMB/CIFS·NFS 공유를 fstab에 등록해 네트워크 드라이브로 붙입니다 (v0.63.0+). 진실의 원천은 `/etc/fstab` 하나이며, 패널이 만든 항목은 앞줄의 `# sfpanel-netshare` 마커로 구분합니다 — 손으로 쓴 항목은 읽되 절대 고치거나 지우지 않습니다. SMB 비밀번호는 fstab에 넣지 않고 0600 자격증명 파일에 따로 둡니다.

| 메서드 | 경로 | 설명 |
|--------|------|------|
| GET | `/disks/network-shares` | 등록된 공유 목록(마운트 상태 포함). 마운트마다 3초 안에 답하지 않으면 `unresponsive: true` (v0.112.0+) |
| POST | `/disks/network-shares` | 공유 등록 + 마운트. 다른 것이 쓰는 폴더면 `409 SHARE_EXISTS`(`mount`, `source`), 같은 공유면 설정을 바꾼다(v0.114.1+). Body: `{ type: "smb"\|"nfs", source, mount_point, username?, password?, options? }` |
| POST | `/disks/network-shares/remove` | fstab 항목까지 제거 |
| POST | `/disks/network-shares/mount` | 등록된 공유 마운트 |
| POST | `/disks/network-shares/unmount` | 언마운트(등록은 유지) |
| POST | `/disks/network-shares/test` | 등록 전 접속 확인 |
| GET | `/disks/network-shares/discover` | 호스트가 내보내는 공유 검색 |
| GET | `/disks/network-shares/tools` | `cifs-utils` / `nfs-common` 설치 여부 |
| POST | `/disks/network-shares/tools/install` | 위 패키지 설치 |

---

## Cron 작업 API (`/api/v1/cron`)

### GET /api/v1/cron
root 사용자의 crontab 전체 목록 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "id": 0,
      "schedule": "0 * * * *",
      "command": "/usr/bin/backup.sh",
      "enabled": true,
      "raw": "0 * * * * /usr/bin/backup.sh",
      "type": "job"
    },
    {
      "id": 1,
      "schedule": "",
      "command": "SHELL=/bin/bash",
      "enabled": true,
      "raw": "SHELL=/bin/bash",
      "type": "env"
    }
  ]
}
```

**CronJob 객체 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `id` | number | 줄 번호 기반 인덱스 (0부터 시작) |
| `schedule` | string | 크론 스케줄 표현식 (job 타입만) |
| `command` | string | 실행 명령어 또는 줄 내용 |
| `enabled` | boolean | 활성화 여부 (주석 처리 = 비활성) |
| `raw` | string | 원본 줄 텍스트 |
| `type` | string | `"job"` \| `"env"` \| `"comment"` |

---

### POST /api/v1/cron
새 cron 작업 추가.

- **인증 필요**: 예

**Request Body:**
```json
{
  "schedule": "0 2 * * *",
  "command": "/usr/bin/backup.sh"
}
```

**Response (200):** 생성된 CronJob 객체

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | schedule 또는 command 누락 |
| `INVALID_SCHEDULE` | 400 | 유효하지 않은 크론 스케줄 형식 |

지원하는 스케줄 형식:
- 5필드 표준: `분 시 일 월 요일` (예: `0 2 * * *`)
- 예약 키워드: `@reboot`, `@yearly`, `@annually`, `@monthly`, `@weekly`, `@daily`, `@midnight`, `@hourly`

---

### PUT /api/v1/cron/:id
기존 cron 작업 수정.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 줄 번호 기반 인덱스 |

**Request Body:**
```json
{
  "schedule": "0 3 * * *",
  "command": "/usr/bin/backup.sh --full",
  "enabled": true,
  "expected_raw": "0 2 * * * /usr/bin/backup.sh"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `schedule` | string | 예 | 크론 스케줄 |
| `command` | string | 예 | 실행 명령어 |
| `enabled` | boolean | 아니오 | `false`이면 주석 처리하여 비활성화 (기본값: `true`) |
| `expected_raw` | string | 아니오 | 목록에서 읽은 그 줄의 `raw`. 지금 그 번호의 줄이 다르면 **409 `CRON_CONFLICT`**로 거부합니다. `id`는 줄 번호라 위쪽 줄이 바뀌면 다른 작업을 가리킵니다 |

**Response (200):** 수정된 CronJob 객체

---

### DELETE /api/v1/cron/:id
cron 작업 삭제 (crontab에서 해당 줄 제거). `?expected_raw=<raw>`를 주면 그 줄이 맞을 때만 지웁니다(아니면 **409 `CRON_CONFLICT`**). `POST /api/v1/cron/:id/run`도 같은 파라미터를 받으며, crontab에서 그 줄 위에 있는 `SHELL`과 변수를 적용해 실행합니다.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 줄 번호 기반 인덱스 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "job deleted"
  }
}
```

---

## 로그 뷰어 API (`/api/v1/logs`)

### GET /api/v1/logs/sources
사용 가능한 로그 소스 목록 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "id": "syslog",
      "name": "System Log",
      "path": "/var/log/syslog",
      "size": 1048576,
      "exists": true
    }
  ]
}
```

**지원하는 로그 소스:**
| ID | 이름 | 경로 | 파일이 없을 때 (저널) |
|----|------|------|------|
| `syslog` | System Log | `/var/log/syslog` | `journalctl` (전체) |
| `auth` | Auth Log | `/var/log/auth.log` | `journalctl SYSLOG_FACILITY=4 SYSLOG_FACILITY=10` |
| `kern` | Kernel Log | `/var/log/kern.log` | `journalctl _TRANSPORT=kernel` |
| `firewall` | Firewall | `/var/log/kern.log` (`UFW\|DOCKER-USER` 필터) | `journalctl _TRANSPORT=kernel --grep 'UFW\|DOCKER-USER'` |
| `sfpanel` | SFPanel | `/var/log/sfpanel/sfpanel.log` (설정의 로그 경로) | — |
| `dpkg` | Package Manager | `/var/log/dpkg.log` | — |
| `fail2ban` | Fail2ban | `/var/log/fail2ban.log` | — |
| `pve-firewall` | Proxmox Firewall | `/var/log/pve-firewall.log` (Proxmox VE 호스트에만) | — |

Debian 12 이후(그리고 Proxmox VE)는 rsyslog를 설치하지 않아 syslog/auth.log/kern.log가 없습니다. 이 네 소스는 파일이 없고 `journalctl`이 있으면 저널에서 읽습니다: 목록에 `exists: true`, `journal: true`, `path`는 위 저널 선택식, `size`는 0. 읽기는 `journalctl --no-pager -q -o short-iso-precise -n <lines> …`(Commander), 실시간(`/ws/logs`)은 `journalctl -f …`(요청 컨텍스트에 묶인 os/exec 스트림)입니다. 저널에서 읽을 때 `total_lines`는 돌려준 줄 수입니다.

---

### GET /api/v1/logs/read
로그 파일의 마지막 N줄 읽기.

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 기본값 | 설명 |
|----------|------|------|--------|------|
| `source` | string | 예 | - | 로그 소스 ID (위 테이블 참조) |
| `lines` | number | 아니오 | `100` | 읽을 줄 수 (최대 5000) |
| `q` | string | 아니오 | - | 이 글자가 든 줄만 (대소문자 무시, 200자까지). 정규식이 아님 |
| `errors` | `1` | 아니오 | - | 오류를 알리는 줄만 |

`q`나 `errors`를 주면 로그 전체와 바로 앞에 넘긴 파일(`<경로>.1`, 압축되지 않았을 때)을 훑어 마지막 `lines`줄을 돌려주고, `total_lines`는 찾은 줄 수, `searched`는 `true`입니다. 저널에서 읽는 로그는 `--grep`과 `-p err`로 찾습니다. 0.111 이전 서버는 두 값을 모르고 마지막 줄을 그대로 돌려주며 `searched`가 없습니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "source": "syslog",
    "lines": [
      "Feb 25 10:00:00 server kernel: ...",
      "Feb 25 10:00:01 server sshd: ..."
    ],
    "total_lines": 2
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_SOURCE` | 400 | source 파라미터 누락 |
| `INVALID_SOURCE` | 400 | 알 수 없는 로그 소스 |
| `INVALID_LINES` | 400 | lines가 양의 정수가 아님 |
| `LOG_NOT_FOUND` | 404 | 로그 파일이 디스크에 존재하지 않음 |

---

### POST /api/v1/logs/custom-sources
커스텀 로그 소스 추가. `custom_log_sources` 테이블에 저장, source_id는 `custom-<slug>`.

- **인증 필요**: 예
- **Request Body**: `{ "name": "string", "path": "/absolute/path.log" }`
- **경로 제약**: 절대 경로 + 허용 루트(`/var/log/`·`/opt/`)의 세그먼트 경계 내, 심볼릭 링크 해석 재검증.

**Response (200):** `{ "id": <int>, "source": "custom-<slug>" }`

**에러:** `INVALID_PATH`(400) 허용 목록 밖 또는 비절대 경로.

---

### DELETE /api/v1/logs/custom-sources/:id
커스텀 로그 소스 삭제 (built-in 소스는 삭제 불가).

- **인증 필요**: 예
- **Path**: `id` — 커스텀 소스 행 ID

**Response (200):** `{ "message": "deleted" }`

---

## 패키지 관리 API (`/api/v1/packages`)

### GET /api/v1/packages/updates
`apt-get update` 후 업데이트 가능한 패키지 목록 조회 (`apt list --upgradable`, `LC_ALL=C`로 실행해 호스트 언어와 무관하게 `current_version`을 읽음).

- **인증 필요**: 예

일부 저장소만 받지 못한 `apt-get update`(예: 구독 없는 Proxmox VE의 enterprise 저장소 401)는 실패가 아닙니다. 나머지 저장소로 목록을 만들고, 받지 못한 저장소를 `warnings`로 알립니다 (`APT_REPO_UNAUTHORIZED` / `APT_REPO_FAILED`, `details.uri`).

**Response (200):**
```json
{
  "success": true,
  "data": {
    "updates": [
      {
        "name": "nginx",
        "current_version": "1.24.0-1",
        "new_version": "1.24.0-2",
        "arch": "amd64"
      }
    ],
    "total": 1,
    "last_checked": "2026-02-26T10:00:00Z",
    "warnings": [
      {
        "code": "APT_REPO_UNAUTHORIZED",
        "message": "repository https://enterprise.proxmox.com/debian/pve refused access (401)",
        "details": { "uri": "https://enterprise.proxmox.com/debian/pve" }
      }
    ]
  }
}
```
`warnings`는 받지 못한 저장소가 있을 때만 있습니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `APT_TRANSACTION_RUNNING` | 409 | 패키지 트랜잭션이 실행 중 (`details.id`, `details.kind`) |
| `APT_UPDATE_ERROR` | 409 | 패널 밖의 프로세스가 dpkg 잠금을 쥐고 있음 |
| `APT_UPDATE_ERROR` | 500 | 어떤 목록도 갱신하지 못한 `apt-get update` 실패 (apt의 `E:` 줄 포함) |

---

### POST /api/v1/packages/upgrade
패키지 업그레이드를 **패키지 트랜잭션**으로 실행 (아래 "패키지 트랜잭션" 참조). 특정 패키지 지정 가능.

- **인증 필요**: 예

**Request Body:**
```json
{
  "packages": ["nginx", "curl"]
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `packages` | string[] | 아니오 | 업그레이드할 패키지 목록. 비어있으면 전체 업그레이드 |

먼저 `apt-get update`를 실행하고(일부 저장소만 실패하면 경고를 남기고 계속, 그 밖의 실패면 아무것도 바꾸지 않고 종료), 이어서 다음 명령을 트랜잭션 유닛에서 실행합니다. 모두 `-o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold`를 붙여, 운영자가 고친 설정 파일은 그대로 두고 새 버전은 `.dpkg-dist`로 남깁니다.

| 경우 | 명령 |
|------|------|
| `packages` 지정 | `apt-get install --only-upgrade -y -- <packages>` |
| 전체, Proxmox VE 호스트 | `apt-get -y dist-upgrade` (Proxmox가 요구하는 방식) |
| 전체, 그 밖의 호스트 | `apt-get -y --with-new-pkgs upgrade` (새 커널 등 업데이트에 필요한 새 패키지는 설치하고, 제거는 하지 않음) |

**응답은 SSE(`text/event-stream`)** 스트림입니다 — 형식은 아래 "패키지 트랜잭션"의 스트림과 같습니다.

**사전 실패 (스트림 시작 전):**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_PACKAGE_NAME` | 400 | 패키지 이름에 허용되지 않는 문자 포함 |
| `APT_TRANSACTION_RUNNING` | 409 | 다른 패키지 트랜잭션이 실행 중 (`details.id`, `details.kind`) |
| `APT_UPGRADE_ERROR` | 409 | 패널 밖의 프로세스(unattended-upgrades, 셸의 apt 등)가 dpkg 잠금을 쥐고 있음 |

---

### POST /api/v1/packages/install
단일 패키지 설치. 요청 안에서 `apt-get install`을 실행하는 단발 호출로, 터미널의 tmux 설치 안내가 씁니다. 패키지 화면의 설치는 `POST /api/v1/packages/install-stream`을 씁니다.

- **인증 필요**: 예

**Request Body:**
```json
{
  "name": "nginx"
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Package nginx installed successfully",
    "output": "..."
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | 패키지 이름 누락 |
| `INVALID_PACKAGE_NAME` | 400 | 허용 문자: `a-zA-Z0-9._+-` |
| `DOCKER_ON_PVE` | 409 | Proxmox VE 호스트에 Docker 엔진을 설치하게 되는 경우 (`details.package`: apt 시뮬레이션이 고른 `docker.io`/`docker-ce`/`moby-engine`). 이미 설치된 엔진의 업그레이드는 해당 없음 |
| `APT_TRANSACTION_RUNNING` | 409 | 패키지 트랜잭션이 실행 중 |
| `APT_INSTALL_ERROR` | 409 | 패널 밖의 프로세스가 dpkg 잠금을 쥐고 있음 |
| `APT_INSTALL_ERROR` | 500 | 설치 실패 |

---

### POST /api/v1/packages/install-stream
패키지 화면의 단일 패키지 설치를 **패키지 트랜잭션**으로 실행 (`apt-get -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold install -y -- <name>`). 요청 본문과 사전 검사는 `POST /api/v1/packages/install`과 같고(`DOCKER_ON_PVE` 포함), 응답은 트랜잭션 스트림(SSE)입니다. `apt-get update`는 실행하지 않습니다.

- **인증 필요**: 예

**Request Body:** `{ "name": "nginx" }`

**사전 실패 (스트림 시작 전):** `MISSING_FIELDS` 400, `INVALID_PACKAGE_NAME` 400, `DOCKER_ON_PVE` 409, `APT_TRANSACTION_RUNNING` 409, `APT_INSTALL_ERROR` 409(외부 dpkg 잠금).

---

### 패키지 트랜잭션

업그레이드(`POST /packages/upgrade`)와 패키지 화면의 설치(`POST /packages/install-stream`)는 apt를 HTTP 요청의 자식이 아니라 노드의 **transient systemd 유닛**으로 실행합니다:

```
systemd-run --unit=sfpanel-apt-<id>.service --collect --quiet --description="SFPanel package <kind>" \
  -p StandardOutput=append:/var/log/sfpanel/apt/<id>.log -p StandardError=inherit \
  --setenv=DEBIAN_FRONTEND=noninteractive -- /bin/sh -c '"$@"; rc=$?; echo "[sfpanel-apt] exit=$rc"; exit $rc' sh apt-get …
```

- 탭을 닫거나, 리버스 프록시·클러스터 릴레이(5분)가 연결을 끊거나, 패널이 재시작해도 **스트리밍만 끊기고 apt는 계속 실행**됩니다. 유닛은 패널의 샌드박스 밖이라 setuid 파일을 푸는 dpkg도 막히지 않습니다.
- 노드당 하나만 실행됩니다. 실행 중에는 업그레이드·설치·제거·업데이트 확인·Docker 설치가 `409 APT_TRANSACTION_RUNNING`(`details.id`, `details.kind`)으로 거절됩니다. 재시작한 패널은 실행 중인 `sfpanel-apt-*` 유닛으로 트랜잭션을 다시 찾습니다.
- 로그는 `/var/log/sfpanel/apt/<id>.log`(설명은 `<id>.json`)에 남고 최근 20개만 보관합니다. `<id>`는 `YYYYMMDD-HHMMSS-xxxx`(UTC).
- systemd가 없는 호스트(컨테이너 등)에서는 같은 명령을 패널의 자식 프로세스로 실행합니다(이 경우 패널 재시작은 apt도 끝냅니다).

**스트림 형식** (`text/event-stream`): 맨 앞에 트랜잭션 id를 SSE 이벤트 id로 보내고, 이어서 로그의 각 줄을 `data:`로 보냅니다(ANSI·비밀 패턴 제거, dpkg 진행률의 CR은 마지막 상태만). 15초 동안 보낼 것이 없으면 `: keepalive` 주석을 보냅니다. 트랜잭션이 끝나면 결과 한 줄과 `[DONE]`으로 끝납니다.
```
id: 20261012-101500-a1b2

data: >>> apt-get update

data: Hit:1 http://deb.debian.org/debian trixie InRelease

data: >>> apt-get -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold -y dist-upgrade

data: Setting up pve-manager (9.2.4) ...

data: >>> Packages upgraded successfully

data: [DONE]
```
결과 줄은 성공 시 `>>> …`, 실패 시 `ERROR: apt-get failed with exit status N`, 유닛이 결과를 남기지 못하고 사라진 경우 `ERROR: apt stopped without saying how it ended …`입니다. 성공·실패의 판단은 결과 줄의 문구가 아니라 `GET /packages/transaction`의 `result`로 하세요 — 구독 없는 Proxmox의 정상 업그레이드 로그에도 enterprise 저장소에 대한 `E:` 줄이 있습니다.

### GET /api/v1/packages/transaction
노드의 패키지 트랜잭션: 실행 중인 것, 없으면 이 프로세스가 마지막으로 실행한 것, 그것도 없으면 `null`.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "transaction": {
      "id": "20261012-101500-a1b2",
      "kind": "upgrade",
      "packages": [],
      "command": "apt-get -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold -y dist-upgrade",
      "started_at": "2026-10-12T10:15:00Z",
      "running": false,
      "result": "success",
      "exit_code": 0,
      "warnings": [
        { "code": "APT_REPO_UNAUTHORIZED", "message": "repository https://enterprise.proxmox.com/debian/pve refused access (401)", "details": { "uri": "https://enterprise.proxmox.com/debian/pve" } }
      ]
    }
  }
}
```

| 필드 | 설명 |
|------|------|
| `kind` | `upgrade` / `install` (재시작한 패널이 설명 파일 없이 찾은 경우 `""`) |
| `running` | 유닛이 아직 실행 중 |
| `result` | 끝난 뒤: `success` / `failed` / `interrupted`(유닛이 중지·강제 종료되어 apt의 결과가 없음) |
| `exit_code` | apt-get의 종료 코드 (`interrupted`나 시작 전 실패에는 없음) |
| `warnings` | 업그레이드 전 `apt-get update`가 받지 못한 저장소 |

### GET /api/v1/packages/transaction/stream
실행 중인(또는 지난) 트랜잭션의 스트림을 다시 받습니다 — 시작한 요청과 같은 형식. 닫았던 화면, 새로고침, 프록시나 클러스터 릴레이가 끊은 스트림을 이어 볼 때 씁니다.

- **인증 필요**: 예

| 파라미터 | 설명 |
|----------|------|
| `id` | 트랜잭션 id (생략하면 현재 트랜잭션). 현재가 아닌 id는 남아 있는 로그로 재생 |
| `skip` | 앞에서 건너뛸 로그 줄 수 — 페이지가 이미 받은 만큼 |

**에러 응답:** `INVALID_ID` 400 (id 형식 오류), `NOT_FOUND` 404 (트랜잭션 또는 로그 없음).

---

### POST /api/v1/packages/remove
단일 패키지 제거. 패키지 트랜잭션이 실행 중이면 `409 APT_TRANSACTION_RUNNING`.

- **인증 필요**: 예

**Request Body:**
```json
{
  "name": "nginx"
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Package nginx removed successfully",
    "output": "..."
  }
}
```

---

### GET /api/v1/packages/search
패키지 검색 (`apt-cache search`). 이름이 같은 것, 그 이름으로 시작하는 것, 이름에 든 것, 설명에 든 것 순으로 최대 50개. `total`은 돌려준 수, `found`는 찾은 수 (v0.113.0+).

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 설명 |
|----------|------|------|------|
| `q` | string | 예 | 검색어 (허용 문자: `a-zA-Z0-9._+-`) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "packages": [
      {
        "name": "nginx-core",
        "description": "nginx web/proxy server (standard version)"
      }
    ],
    "total": 1,
    "query": "nginx"
  }
}
```

---

### GET /api/v1/packages/docker-status
Docker 및 Docker Compose 설치/실행 상태 확인.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "installed": true,
    "version": "Docker version 27.5.1, build abcdef",
    "running": true,
    "compose_available": true,
    "compose_v1_only": false,
    "proxmox_host": false,
    "forward_policy": "DROP",
    "bridge_nf_call_iptables": null
  }
}
```

| 필드 | 설명 |
|------|------|
| `compose_available` | `docker compose`(v2 플러그인, 스택이 쓰는 것)가 있음. 예전 `docker-compose` 바이너리만으로는 `false` |
| `compose_v1_only` | `docker-compose` v1 바이너리만 있음 |
| `proxmox_host` | Proxmox VE 호스트 — 화면은 Docker 설치 대신 VM/LXC 안내를 보여줌 |
| `forward_policy` | (Docker 설치 시) filter 테이블 FORWARD 정책 (`iptables -S FORWARD`). dockerd가 포워딩을 직접 켤 때 `DROP`으로 바꿈 |
| `bridge_nf_call_iptables` | (Docker 설치 시) 브리지를 지나는 프레임이 iptables를 거치는지. `null`은 br_netfilter 미로드(거치지 않음) |

---

### POST /api/v1/packages/install-docker
Docker Engine 설치 (get.docker.com 스크립트 사용). SSE(Server-Sent Events)로 설치 진행 상황 실시간 스트리밍.

- **인증 필요**: 예
- **응답 형식**: `text/event-stream` (표준 JSON 응답이 아님)

**사전 실패 (스트림 시작 전):**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `DOCKER_ON_PVE` | 409 | Proxmox VE 호스트 — Docker의 FORWARD DROP 정책이 게스트 네트워크를 끊을 수 있어 설치하지 않음. VM이나 LXC 컨테이너 안에 설치 |
| `APT_TRANSACTION_RUNNING` | 409 | 패키지 트랜잭션이 실행 중 (스크립트가 apt를 실행하므로) |

**Response:** SSE 스트림
```
data: >>> Downloading Docker install script from https://get.docker.com ...

data: >>> Running install script (this may take a few minutes) ...

data: [설치 로그 줄...]

data: >>> Docker installation completed successfully!

data: [DONE]
```

마지막 줄 `[DONE]`이 설치 완료를 나타냅니다. 에러 발생 시 `ERROR:` 접두사가 붙은 메시지 후 `[DONE]`.

---

## Docker API (`/api/v1/docker`)

> Docker 소켓이 없는 동안에는 이 그룹의 모든 라우트가 `503 DOCKER_UNAVAILABLE`로 답합니다 (v0.78.9+, 위 "조건부 라우트 등록").

### 컨테이너

#### GET /api/v1/docker/containers
전체 컨테이너 목록 조회 (실행 중 + 중지된 것 모두).

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "Id": "abc123...",
      "Names": ["/my-container"],
      "Image": "nginx:latest",
      "State": "running",
      "Status": "Up 3 hours",
      "Ports": [
        {
          "PrivatePort": 80,
          "PublicPort": 8080,
          "Type": "tcp"
        }
      ],
      "Created": 1740000000
    }
  ]
}
```

> 참고: Docker SDK의 원본 구조체를 반환하므로 필드명이 PascalCase입니다.

- `stop_requested`: 0이 아닌 코드로 끝났지만 누군가 멈추라고 한 컨테이너에만 `true`로 붙습니다. 이런 컨테이너는 실패로 세지 않습니다. 기록된 Docker 이벤트(`container_events`)로 판정하고, 그 종료의 기록이 없으면 코드 130·137·143을 멈춘 것으로 봅니다(메모리 부족으로 끝난 것은 제외). 멈춘 뒤 다시 시작하지 못한 컨테이너에는 붙지 않습니다.
- `start_failed`: 시작하지 못한 컨테이너에만 `true`로 붙습니다(Docker가 시작 오류를 적어 두었고 종료 코드가 0이 아닌 것). `compose up` 뒤 포트가 이미 쓰이고 있을 때처럼 한 번도 뜨지 못했으면 `State`는 `created`이고, 전에 돌던 것이면 `exited`입니다. 이때 `Status`의 시각은 지난번에 끝난 때라서, 화면은 "시작 실패"라고만 적습니다. 이런 컨테이너는 실패로 셉니다.
- `dismissed`: 홈에서 치워 두었거나 계속 숨긴 컨테이너에만 `true`로 붙습니다(`POST /system/attention/dismiss`).

앞의 두 필드 모두 해당하지 않으면 없고, Docker가 제때 답하지 않아 알 수 없는 컨테이너에도 없습니다. Docker에 자세한 상태를 묻는 시간은 컨테이너 모두를 합해 1초이고, 연결이 끊긴 네트워크 드라이브 때문에 시작이 끝나지 않는 컨테이너에 대해서는 답이 오지 않습니다. Compose 서비스 목록(`GET /docker/compose/:project/services`)의 행에도 같은 필드가 있습니다.

---

#### POST /api/v1/docker/containers
독립(standalone) 컨테이너 생성 — compose 파일이나 셸 없이 UI에서 단일 컨테이너 실행 (v0.23.0+). 이미지가 로컬에 없으면 먼저 풀합니다. Docker create API의 검증된 부분집합이며 full HostConfig 패스스루가 아닙니다.

- **인증 필요**: 예

**Request Body:**
```json
{
  "name": "my-app",
  "image": "nginx:latest",
  "command": ["nginx", "-g", "daemon off;"],
  "env": ["KEY=VALUE"],
  "ports": [
    { "host_ip": "", "host_port": "8080", "container_port": "80", "protocol": "tcp" }
  ],
  "volumes": ["/host/path:/container/path:ro"],
  "restart_policy": "unless-stopped",
  "network": "bridge",
  "auto_start": true,
  "acknowledge_risks": false
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `image` | string | 예 | 이미지 참조 (검증됨; 없으면 풀) |
| `name` | string | 아니오 | 컨테이너 이름 (검증됨) |
| `command` | string[] | 아니오 | 명령 오버라이드 |
| `env` | string[] | 아니오 | `["KEY=VALUE"]` 형식 환경변수 |
| `ports` | array | 아니오 | `{host_ip, host_port, container_port, protocol}`. `host_port`는 비우면 랜덤, 지정 시 1–65535 |
| `volumes` | string[] | 아니오 | `["/host:/container[:ro]"]` 바인드 마운트 |
| `restart_policy` | string | 아니오 | `no`\|`always`\|`unless-stopped`\|`on-failure` (기본 `no`) |
| `network` | string | 아니오 | 네트워크 이름/모드 |
| `auto_start` | boolean | 아니오 | 생성 후 즉시 시작 여부 |
| `acknowledge_risks` | boolean | 아니오 | 위험 계층 승인 (아래) |

**볼륨 안전성 검사:** `volumes`는 그대로 Docker의 `HostConfig.Binds`가 되므로, compose 엔드포인트와 **같은 두 계층**을 통과해야 합니다 (`composex.AnalyzeCreate`). 호스트 경로가 `/etc/sfpanel`, `/var/lib/sfpanel`, `/root/.ssh`, `/etc/sudoers.d` 이거나 그 하위이면 `COMPOSE_FORBIDDEN`으로 거부되며 `acknowledge_risks`로도 풀리지 않습니다. docker.sock·`/`·`/etc`·`/home` 등 나머지 위험 바인드는 `COMPOSE_RISKY`로 거부되고, 운영자에게 어떤 경로를 요구하는지 보여준 뒤 같은 요청에 `"acknowledge_risks": true`를 실으면 진행됩니다. 메시지는 발견된 모든 항목을 `; `로 이어 붙인 문장입니다. 바인드가 아닌 항목(이름 있는 볼륨 등)은 검사 대상이 아닙니다. `network`도 함께 봅니다 — 이 값은 그대로 `HostConfig.NetworkMode`가 되므로 `host`는 compose의 `network_mode: host`와 같은 것이고, 같은 등급(위험, 금지가 아님)으로 `COMPOSE_RISKY` 거부 후 `acknowledge_risks`로 진행합니다. 이름 있는 네트워크는 검사에 걸리지 않습니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "id": "abc123...",
    "message": "container created"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_BODY` | 400 | 잘못된 요청 본문 |
| `INVALID_REQUEST` | 400 | image 누락 또는 잘못된 이미지 참조 |
| `INVALID_NAME` | 400 | 잘못된 컨테이너 이름 |
| `INVALID_VALUE` | 400 | 잘못된 restart policy 또는 호스트 포트 |
| `COMPOSE_RISKY` | 400 | 위험 바인드 — `acknowledge_risks`로 승인 가능 |
| `COMPOSE_FORBIDDEN` | 400 | 패널 자신의 비밀 경로 바인드 — 승인 불가 |
| `DOCKER_ERROR` | 500 | 생성/풀 실패 |

---

#### GET /api/v1/docker/containers/:id/inspect
컨테이너 상세 정보 조회.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 컨테이너 ID 또는 이름 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "id": "abc123def456...",
    "name": "my-container",
    "image": "nginx:latest",
    "state": "running",
    "started_at": "2026-02-25T10:00:00Z",
    "finished_at": "0001-01-01T00:00:00Z",
    "restart_count": 0,
    "platform": "linux",
    "cmd": "nginx -g daemon off;",
    "entrypoint": "/docker-entrypoint.sh",
    "working_dir": "/",
    "hostname": "abc123",
    "ports": [
      {
        "container_port": "80",
        "protocol": "tcp",
        "host_ip": "0.0.0.0",
        "host_port": "8080"
      }
    ],
    "env": [
      "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
      "NGINX_VERSION=1.24.0"
    ],
    "mounts": [
      {
        "type": "bind",
        "source": "/host/path",
        "destination": "/container/path",
        "mode": "rw",
        "rw": "true"
      }
    ],
    "networks": [
      {
        "name": "bridge",
        "ip_address": "172.17.0.2",
        "gateway": "172.17.0.1",
        "mac_address": "02:42:ac:11:00:02"
      }
    ]
  }
}
```

---

#### GET /api/v1/docker/containers/:id/stats
컨테이너 CPU/메모리 사용량 조회 (단일 스냅샷).

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 컨테이너 ID 또는 이름 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "cpu_percent": 2.5,
    "mem_usage": 52428800,
    "mem_limit": 8388608000,
    "mem_percent": 0.625
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `cpu_percent` | number | CPU 사용률 (%) |
| `mem_usage` | number | 메모리 사용량 (bytes) |
| `mem_limit` | number | 메모리 제한 (bytes) |
| `mem_percent` | number | 메모리 사용률 (%) |

---

#### GET /api/v1/docker/containers/:id/metrics
컨테이너 CPU/메모리 **히스토리** 조회(관측성 탭). 백그라운드 수집기가 `container_metrics_history` 테이블에 적재한 시계열을 윈도우 단위로 반환. 관측성(observability)이 비활성이면 빈 데이터.

- **인증 필요**: 예
- **Path**: `id` — 컨테이너 ID 또는 이름
- **쿼리 파라미터**: `range` — `1h`(기본)/`6h`/`24h`

**Response (200):** `data`는 `{ ts, cpu_percent, mem_percent, mem_bytes }` 포인트 배열.

---

#### GET /api/v1/docker/containers/:id/events
컨테이너 **수명주기 이벤트** 타임라인(die/oom/restart/health 등). `container_events` 테이블에 적재된 이벤트를 최신순으로 반환.

- **인증 필요**: 예
- **Path**: `id` — 컨테이너 ID 또는 이름
- **쿼리 파라미터**: `limit`(기본 50), `before`(Unix ms 커서, 페이지네이션)

**Response (200):** `data`는 `{ ts, event_type, exit_code, detail }` 이벤트 배열.

---

#### POST /api/v1/docker/containers/:id/start
컨테이너 시작.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "container started"
  }
}
```

---

#### POST /api/v1/docker/containers/:id/stop
컨테이너 중지.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "container stopped"
  }
}
```

---

#### POST /api/v1/docker/containers/:id/restart
컨테이너 재시작.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "container restarted"
  }
}
```

---

#### DELETE /api/v1/docker/containers/:id
컨테이너 삭제 (강제).

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "container removed"
  }
}
```

---

### 이미지

#### GET /api/v1/docker/images
로컬 Docker 이미지 목록 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "Id": "sha256:abc123...",
      "RepoTags": ["nginx:latest"],
      "Size": 142000000,
      "Created": 1740000000
    }
  ]
}
```

---

#### POST /api/v1/docker/images/pull
이미지 풀(pull). 동기식으로 완료될 때까지 대기.

- **인증 필요**: 예

**Request Body:**
```json
{
  "image": "nginx:latest"
}
```

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "image pulled",
    "image": "nginx:latest"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | image 필드 누락 |

---

#### DELETE /api/v1/docker/images/:id
이미지 삭제.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 이미지 ID 또는 태그 (URL 인코딩 필요) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "image removed"
  }
}
```

---

### 볼륨

#### GET /api/v1/docker/volumes
Docker 볼륨 목록 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "Name": "my-volume",
      "Driver": "local",
      "Mountpoint": "/var/lib/docker/volumes/my-volume/_data",
      "CreatedAt": "2026-02-25T10:00:00Z"
    }
  ]
}
```

---

#### POST /api/v1/docker/volumes
볼륨 생성.

- **인증 필요**: 예

**Request Body:**
```json
{
  "name": "my-volume"
}
```

**Response (200):** 생성된 볼륨 객체 (Docker SDK 형식)

---

#### DELETE /api/v1/docker/volumes/:name
볼륨 삭제.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `name` | 볼륨 이름 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "volume removed"
  }
}
```

---

### 네트워크

#### GET /api/v1/docker/networks
Docker 네트워크 목록 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "Id": "abc123...",
      "Name": "bridge",
      "Driver": "bridge",
      "Scope": "local"
    }
  ]
}
```

---

#### POST /api/v1/docker/networks
네트워크 생성.

- **인증 필요**: 예

**Request Body:**
```json
{
  "name": "my-network",
  "driver": "bridge"
}
```

| 필드 | 타입 | 필수 | 기본값 | 설명 |
|------|------|------|--------|------|
| `name` | string | 예 | - | 네트워크 이름 |
| `driver` | string | 아니오 | `"bridge"` | 네트워크 드라이버 |

**Response (200):** 생성된 네트워크 객체 (Docker SDK 형식)

---

#### DELETE /api/v1/docker/networks/:id
네트워크 삭제.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 네트워크 ID 또는 이름 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "network removed"
  }
}
```

---

### Docker Compose

#### GET /api/v1/docker/compose
전체 Compose 프로젝트 목록 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "id": 1,
      "name": "my-project",
      "yaml_path": "/var/lib/sfpanel/compose/my-project/docker-compose.yml",
      "status": "running",
      "created_at": "2026-02-25T10:00:00Z"
    }
  ]
}
```

---

#### POST /api/v1/docker/compose
새 Compose 프로젝트 생성.

- **인증 필요**: 예

**Request Body:**
```json
{
  "name": "my-project",
  "yaml": "version: '3'\nservices:\n  web:\n    image: nginx:latest\n    ports:\n      - '8080:80'",
  "acknowledge_risks": false
}
```

**`acknowledge_risks`** (선택, 기본 `false`): compose 안전성 검사는 두 단계입니다.
- `COMPOSE_RISKY` (400) — `privileged`, host 네임스페이스, `/var/run/docker.sock` 등 민감 바인드, 위험 capability, `security_opt: unconfined`, `devices`. 모든 findings가 메시지에 나열되며, 같은 요청에 `"acknowledge_risks": true`를 넣으면 통과합니다.
- `COMPOSE_FORBIDDEN` (400) — 호스트 경로가 `/etc/sfpanel`, `/var/lib/sfpanel`, `/root/.ssh`, `/etc/sudoers.d` 이거나 그 하위인 바인드. 패널의 JWT 서명 키·클러스터 CA 키·데이터베이스가 있는 곳이라 `acknowledge_risks`로도 풀리지 않습니다. 서비스의 `volumes`뿐 아니라 최상위 `secrets.*.file`·`configs.*.file`과 명명 볼륨의 `driver_opts.device`도 같은 계층으로 검사합니다 — 셋 다 컨테이너 안에 호스트 경로를 넣는 문서 형태이고, 뒤의 둘은 서비스 쪽에 호스트 경로가 아예 나타나지 않습니다.
- `INVALID_YAML` (400) — compose 문서 자체를 읽을 수 없음.

**Response (200):** 생성된 ComposeProject 객체

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | name 또는 yaml 누락 |
| `COMPOSE_RISKY` | 400 | 위험 패턴 발견, `acknowledge_risks` 미설정 |
| `COMPOSE_FORBIDDEN` | 400 | 패널 자체 경로 바인드 (승인 불가) |
| `INVALID_YAML` | 400 | compose 문서 파싱 실패 |

---

#### POST /api/v1/docker/compose/import
GitHub 저장소의 compose 파일을 한 번 읽어 새 스택으로 만듭니다 (지속적인 연결 없음, v0.49.0부터 go-git 대신 GitHub Contents API 단건 fetch). 네트워크 fetch 타임아웃 30초.

- **인증 필요**: 예

**Request Body:**
```json
{
  "url": "https://github.com/user/repo",
  "branch": "main",
  "path": "docker-compose.yml",
  "token": "<private 저장소용 PAT, 선택>",
  "name": "my-stack",
  "acknowledge_risks": false
}
```

- `url`: GitHub HTTPS URL만 허용 (`https://github.com/<user>/<repo>[.git]`)
- `branch`: 생략 시 `main`, `path`: 생략 시 `docker-compose.yml` — 경로는 마디마다 이스케이프되므로 `#`·`?`가 든 파일 이름도 그대로 받는다
- `name`: 소문자·숫자·하이픈 1~50자
- **`acknowledge_risks`** (선택, 기본 `false`): 가져온 파일에 대해 `POST /api/v1/docker/compose`와 동일한 두 단계 검사가 돌아갑니다. `COMPOSE_RISKY`는 같은 요청에 `"acknowledge_risks": true`를 넣으면 통과하고, `COMPOSE_FORBIDDEN`(`/etc/sfpanel`, `/var/lib/sfpanel`, `/root/.ssh`, `/etc/sudoers.d` 바인드)은 승인해도 거부됩니다.

**Response (200):** `{ "project_name": "my-stack" }`

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | URL/이름 형식 위반(`https://github.com/<owner>/.git` 포함), 경로에 빈 마디·`.`·`..`·`\`·NUL, 바디 파싱 실패 |
| `GIT_AUTH_FAILED` | 400 | GitHub가 PAT를 거부함(401), 또는 사용량 제한이 아닌 403(권한 없는 토큰, SSO). 401이 아닌 이유: 브라우저는 401을 패널 세션 만료로 읽는다 |
| `GIT_RATE_LIMITED` | 429 | GitHub 사용량 제한(익명은 주소당 시간당 60회): GitHub의 429, 또는 `X-RateLimit-Remaining: 0`이나 `Retry-After`가 붙은 403. `details`: `reset_at`(RFC 3339 UTC), `limit`, `retry_after`(초) — GitHub가 알려 준 것만 |
| `GIT_REPO_NOT_FOUND` | 404 | 저장소 없음(토큰 없이 본 private 저장소도 같다) |
| `GIT_PATH_NOT_FOUND` | 404 | 해당 경로에 파일 없음 |
| `FILE_TOO_LARGE` | 400 | 파일이 8 MiB를 넘음 (자르지 않고 거부) |
| `COMPOSE_RISKY` | 400 | 위험 패턴 발견, `acknowledge_risks` 미설정 |
| `COMPOSE_FORBIDDEN` | 400 | 패널 자체 경로 바인드 (승인 불가) |
| `INVALID_YAML` | 400 | compose 문서 파싱 실패 |
| `STACK_ALREADY_EXISTS` | 409 | 같은 이름의 스택이 이미 있음 |
| `GIT_CLONE_FAILED` | 500 | 그 밖의 fetch 실패 |

---

#### GET /api/v1/docker/compose/:project
특정 Compose 프로젝트 상세 정보 및 YAML 내용 조회.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "project": {
      "id": 1,
      "name": "my-project",
      "yaml_path": "/var/lib/sfpanel/compose/my-project/docker-compose.yml",
      "status": "running",
      "created_at": "2026-02-25T10:00:00Z"
    },
    "yaml": "version: '3'\nservices:\n  web:\n    image: nginx:latest"
  }
}
```

---

#### PUT /api/v1/docker/compose/:project
Compose 프로젝트 YAML 업데이트.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Request Body:**
```json
{
  "yaml": "version: '3'\nservices:\n  web:\n    image: nginx:alpine",
  "acknowledge_risks": false
}
```

**`acknowledge_risks`** (선택, 기본 `false`): compose 안전성 검사는 두 단계입니다.
- `COMPOSE_RISKY` (400) — `privileged`, host 네임스페이스, `/var/run/docker.sock` 등 민감 바인드, 위험 capability, `security_opt: unconfined`, `devices`. 모든 findings가 메시지에 나열되며, 같은 요청에 `"acknowledge_risks": true`를 넣으면 통과합니다.
- `COMPOSE_FORBIDDEN` (400) — 호스트 경로가 `/etc/sfpanel`, `/var/lib/sfpanel`, `/root/.ssh`, `/etc/sudoers.d` 이거나 그 하위인 바인드. 패널의 JWT 서명 키·클러스터 CA 키·데이터베이스가 있는 곳이라 `acknowledge_risks`로도 풀리지 않습니다. 서비스의 `volumes`뿐 아니라 최상위 `secrets.*.file`·`configs.*.file`과 명명 볼륨의 `driver_opts.device`도 같은 계층으로 검사합니다 — 셋 다 컨테이너 안에 호스트 경로를 넣는 문서 형태이고, 뒤의 둘은 서비스 쪽에 호스트 경로가 아예 나타나지 않습니다.
- `INVALID_YAML` (400) — compose 문서 자체를 읽을 수 없음.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "project updated"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_FIELDS` | 400 | yaml 누락 |
| `COMPOSE_RISKY` | 400 | 위험 패턴 발견, `acknowledge_risks` 미설정 |
| `COMPOSE_FORBIDDEN` | 400 | 패널 자체 경로 바인드 (승인 불가) |
| `INVALID_YAML` | 400 | compose 문서 파싱 실패 |

---

#### DELETE /api/v1/docker/compose/:project
Compose 프로젝트 삭제.

- **인증 필요**: 예
- 같은 폴더에서 시작된 다른 compose 프로젝트의 컨테이너가 있으면 아무것도 하지 않고 **409 `COMPOSE_FOLDER_SHARED`**(details `projects`)로 거부합니다. 폴더를 지우면 그 프로젝트의 파일도 함께 없어지기 때문입니다.
- 한 폴더에 프로젝트가 둘 이상일 때 스택으로 보는 것은 폴더 자신의 compose 파일로 시작한 것, 없으면 compose가 폴더 이름으로 붙이는 이름의 것, 그것도 없으면 가장 오래된 것입니다. 목록의 수, 서비스, 편집기가 여는 파일, 중지·배포 명령이 모두 이 하나를 따릅니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "project deleted"
  }
}
```

---

#### POST /api/v1/docker/compose/:project/up
Compose 프로젝트 시작 (`docker compose up -d`).

- **인증 필요**: 예
- **배포 직전 재검사**: `.env` 치환까지 끝난 설정(`docker compose config`)이 `/etc/sfpanel`, `/var/lib/sfpanel`, `/root/.ssh`, `/etc/sudoers.d`를 바인드하면 시작이 거부됩니다. 저장 시점 검사는 `${VAR}` 형태의 텍스트만 보므로, 금지 계층이 실제로 강제되는 지점은 여기입니다. 응답은 `COMPOSE_ERROR` (500)이고 메시지에 해당 경로가 담깁니다. 설정을 해석할 수 없거나 해석된 문서를 읽을 수 없어도 무엇을 바인드하는지 모르므로 시작을 거부합니다(같은 `COMPOSE_ERROR` (500), 메시지에 compose의 이유). 이 검사는 `up`에만 걸리므로 깨진 프로젝트도 중지·`down`·삭제는 됩니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "output": "Creating network... Creating container..."
  }
}
```

---

#### POST /api/v1/docker/compose/:project/down
Compose 프로젝트 중지 (`docker compose down`).

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "output": "Stopping container... Removing container..."
  }
}
```

---

## 방화벽 API — UFW (`/api/v1/firewall`)

### GET /api/v1/firewall/status
UFW 방화벽 현재 상태 조회 (활성 여부, 기본 정책), 이 호스트의 방화벽을 무엇으로 관리하는지, Proxmox VE 호스트면 `pve-firewall status`.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "active": false,
    "default_incoming": "",
    "default_outgoing": "",
    "installed": false,
    "manager": "pve-firewall",
    "pve": { "enabled": false, "running": true, "raw": "Status: disabled/running" }
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `active` | boolean | UFW 활성화 상태 |
| `default_incoming` | string | 기본 인바운드 정책 (예: "deny"). 꺼져 있으면 빈 문자열 (v0.112.0+) |
| `default_outgoing` | string | 기본 아웃바운드 정책 (예: "allow") |
| `installed` | boolean | ufw가 PATH에 있는지. Debian·Proxmox VE는 기본으로 설치하지 않으며, 이는 "비활성"과 다르다 |
| `manager` | string | `ufw` \| `pve-firewall` (ufw가 이미 켜져 있지 않은 Proxmox VE 호스트 — ufw 변경은 거부된다) \| `none` (ufw 미설치) |
| `pve` | object? | Proxmox VE 호스트에서만. `enabled`: 데이터센터 방화벽 옵션, `running`: pve-firewall 데몬, `raw`: 명령 출력(실패 시 오류) |

`installed`/`manager`/`pve`가 없는 응답(이전 버전 노드)은 ufw가 설치된 것으로 읽는다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `UFW_ERROR` | 500 | UFW 상태 조회 실패 |

---

### POST /api/v1/firewall/enable
UFW 방화벽 활성화 (`ufw --force enable`).

- **인증 필요**: 예
- **쿼리 파라미터**: `force` — SSH(22)/패널 포트 허용 규칙이 없을 때 잠금(lockout)을 막기 위해 활성화를 거부합니다. `?force=true`로 오버라이드. (v0.19.x 잠금 가드)

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "UFW enabled successfully",
    "output": "Firewall is active and enabled on system startup"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `FIREWALL_MANAGED_BY_PVE` | 409 | Proxmox VE 호스트에서 ufw가 이미 켜져 있지 않음 (`force`로도 넘을 수 없음) |
| `UFW_LOCKOUT` | 409 | SSH(22)나 패널 포트를 허용하는 규칙이 없음 — 하나가 다른 하나를 대신하지 않는다. `details.access_ports`는 막힐 포트(`"3628"`, `"22, 3628"`), `details.panel_port`는 패널 포트. Proxmox VE 호스트에서는 8006(웹 UI) 허용 규칙이 없을 때도 — 이때 `details.port`는 `"8006"`. 클러스터 노드에서는 클러스터 포트(매니저: gRPC·Raft, 에이전트: gRPC·패널) 허용 규칙이 없을 때도 — `details.cluster_ports`가 빠진 포트 목록(`"3629, 3630"`). `details.ports`는 이유와 관계없이 허용해야 할 포트 전부 (v0.112.0+) |
| `UFW_ENABLE_ERROR` | 500 | UFW 활성화 실패 |

---

### POST /api/v1/firewall/disable
UFW 방화벽 비활성화 (`ufw disable`).

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "UFW disabled successfully",
    "output": "Firewall stopped and disabled on system startup"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `UFW_DISABLE_ERROR` | 500 | UFW 비활성화 실패 |

---

### GET /api/v1/firewall/rules
현재 UFW 규칙 목록 조회 (번호 포함).

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "rules": [
      {
        "number": 1,
        "to": "22/tcp",
        "action": "ALLOW IN",
        "from": "Anywhere",
        "comment": "SSH",
        "v6": false
      }
    ],
    "total": 1
  }
}
```

**UFWRule 객체 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `number` | number | 규칙 번호 (삭제 시 사용) |
| `to` | string | 대상 포트/주소 (예: "22/tcp", "80,443/tcp") |
| `action` | string | 동작 (예: "ALLOW IN", "DENY IN") |
| `from` | string | 소스 주소 (예: "Anywhere", "192.168.1.0/24") |
| `comment` | string | 규칙 코멘트 (선택) |
| `v6` | boolean | IPv6 규칙 여부 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `UFW_ERROR` | 500 | 규칙 목록 조회 실패 |

---

### POST /api/v1/firewall/rules
새 UFW 방화벽 규칙 추가.

- **인증 필요**: 예

**Request Body:**
```json
{
  "action": "allow",
  "port": "22",
  "protocol": "tcp",
  "from": "any",
  "to": "",
  "comment": "SSH"
}
```

| 필드 | 타입 | 필수 | 기본값 | 설명 |
|------|------|------|--------|------|
| `action` | string | 아니오 | `"allow"` | 동작: `allow`, `deny`, `reject`, `limit` |
| `port` | string | 예 | - | 포트 번호, 범위(예: "8000:8080"), 서비스명 |
| `protocol` | string | 아니오 | `"any"` | 프로토콜: `tcp`, `udp`, `any` |
| `from` | string | 아니오 | `""` | 소스 IP/CIDR (빈 값 또는 "any" = 전체) |
| `to` | string | 아니오 | `""` | 대상 IP/CIDR (빈 값 또는 "any" = 전체) |
| `comment` | string | 아니오 | `""` | 규칙 설명 (영숫자, 공백, 기본 구두점만 허용) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Rule added successfully",
    "output": "Rule added"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 잘못된 요청 본문 |
| `INVALID_ACTION` | 400 | 허용되지 않는 action 값 |
| `MISSING_FIELDS` | 400 | port 누락 |
| `INVALID_PORT` | 400 | 유효하지 않은 포트 형식 |
| `INVALID_PROTOCOL` | 400 | 허용되지 않는 protocol 값 |
| `INVALID_FROM_ADDRESS` | 400 | 유효하지 않은 소스 IP/CIDR |
| `INVALID_TO_ADDRESS` | 400 | 유효하지 않은 대상 IP/CIDR |
| `INVALID_COMMENT` | 400 | 코멘트에 허용되지 않는 문자 |
| `FIREWALL_MANAGED_BY_PVE` | 409 | Proxmox VE 호스트에서 ufw가 이미 켜져 있지 않음 |
| `UFW_LOCKOUT` | 409 | deny/reject/limit가 SSH·패널 포트를 막음(`?force=true`로 확인). Proxmox VE 호스트에서는 8006도 — `details.port`가 `"8006"`. 클러스터 노드에서는 클러스터 포트도 — `details.cluster_ports`가 그 포트 하나(`"3629"`) |
| `UFW_ADD_RULE_ERROR` | 500 | 규칙 추가 실패 |

---

### DELETE /api/v1/firewall/rules/:number
UFW 규칙을 번호로 삭제 (`ufw --force delete <number>`).

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `number` | 삭제할 규칙 번호 (양의 정수) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Rule 1 deleted successfully",
    "output": "Rule deleted"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_RULE_NUMBER` | 400 | 유효하지 않은 규칙 번호 (양의 정수가 아님) |
| `FIREWALL_MANAGED_BY_PVE` | 409 | Proxmox VE 호스트에서 ufw가 이미 켜져 있지 않음 |
| `UFW_LOCKOUT` | 409 | SSH나 패널 포트의 마지막 허용 규칙 삭제(`?force=true`로 확인, `details`는 켤 때와 같다). Proxmox VE 호스트에서는 8006의 마지막 허용 규칙도 — `details.port`가 `"8006"`. 클러스터 노드에서는 클러스터 포트의 마지막 허용 규칙도 — `details.cluster_ports`가 이 삭제로 닫히는 포트 목록 |
| `UFW_DELETE_ERROR` | 500 | 규칙 삭제 실패 |

---

### GET /api/v1/firewall/ports
시스템에서 리스닝 중인 TCP/UDP 포트 목록 조회 (`ss -tlnp` + `ss -ulnp`).

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "ports": [
      {
        "protocol": "tcp",
        "address": "0.0.0.0",
        "port": 22,
        "pid": 1234,
        "process": "sshd"
      },
      {
        "protocol": "tcp",
        "address": "::",
        "port": 3628,
        "pid": 5678,
        "process": "sfpanel"
      }
    ],
    "total": 2
  }
}
```

**ListeningPort 객체 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `protocol` | string | 프로토콜 ("tcp" 또는 "udp") |
| `address` | string | 바인딩 주소 (예: "0.0.0.0", "::", "127.0.0.1") |
| `port` | number | 리스닝 포트 번호 |
| `pid` | number | 프로세스 ID (0이면 권한 부족으로 감지 불가) |
| `process` | string | 프로세스 이름 (빈 문자열이면 감지 불가) |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `SS_ERROR` | 500 | ss 명령어 실행 실패 |

---

### GET /api/v1/firewall/docker
Docker가 발행한 포트(NAT `DOCKER` 체인)와 사용자가 추가한 `DOCKER-USER` 체인 규칙을 함께 조회. `iptables`가 없으면 빈 배열을 반환. NAT `DOCKER` 체인을 **1회만** 읽어 두 뷰를 모두 파생합니다 (v0.29.0 dedup). `?node=`로 원격 노드 조회 시 iptables가 없는 노드는 빈 결과.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "ports": [
      { "container_name": "web", "container_ip": "172.17.0.2", "host_port": 8080, "container_port": 80, "protocol": "tcp", "host_ip": "0.0.0.0" }
    ],
    "rules": [
      { "number": 1, "port": 8080, "protocol": "tcp", "source": "192.168.1.0/24", "action": "drop" },
      { "number": 3, "port": 443, "protocol": "tcp", "source": "", "action": "drop", "stale": true }
    ]
  }
}
```

| 필드 | 설명 |
|------|------|
| `ports` | Docker가 발행한 published 포트 (`DockerPublishedPort`) |
| `rules` | `DOCKER-USER` 체인의 사용자 규칙 (`DockerUserRule`). `port`는 호스트 포트. `stale: true`는 v0.78.14 이전 방식으로 컨테이너 주소에 묶였는데 지금 그 주소로 가는 발행 포트가 없어 아무것도 막지 않는 규칙(이때 `port`는 컨테이너 포트) |
| `docker_installed` | `false`일 때만 온다: Docker가 설치되어 있지 않고 두 체인이 모두 없음 (오류가 아님, 예: Proxmox VE 호스트) |

---

### POST /api/v1/firewall/docker/rules
`DOCKER-USER` 체인에 규칙 추가 (컨테이너 published 포트에 대한 소스 기반 허용/차단). v0.78.14부터 규칙은 컨테이너 주소가 아니라 **호스트 포트**로 맞춘다: `-m conntrack --ctstate DNAT --ctorigdstport <port> --ctdir ORIGINAL`. 컨테이너가 재시작으로 다른 주소를 받아도 규칙이 그대로 듣는다. 예전 방식으로 저장된 규칙은 패널이 시작할 때 차단 규칙 옆 LOG 규칙의 `HPORT=`로 호스트 포트를 읽어 바꾼다. iptables는 LOG 접두사를 29자까지만 남기므로, 예전 접두사(`[DOCKER-USER DROP] HPORT=<port> `)는 4자리 포트면 끝 공백이, 5자리 포트면 마지막 숫자까지 잘려 있다(`32400` → `HPORT=3240`). 잘린 접두사는 그 숫자로 시작할 수 있는 포트 가운데 Docker가 지금 그 컨테이너 포트로 전달하는 포트로 정한다(규칙의 주소에 있는 컨테이너가 먼저). 정할 수 없으면 엉뚱한 포트로 옮기지 않고 그대로 두며, 그래도 저장에서는 빠지지 않는다. 저장 파일에서는 빠졌지만 체인에는 남아 있는 예전 규칙도 시작할 때 되찾아 옮기고 저장한다. 새로 쓰는 LOG 접두사는 `[DOCKER-USER DROP] HP=<port> `로, 어떤 포트든 29자 안에 든다.

패널이 쓴 규칙에는 `-m comment --comment sfpanel` 태그가 붙는다. 추가·삭제 때마다 `/var/lib/sfpanel/docker-user.rules`에는 **패널의 규칙만**(태그가 있거나, 태그 이전의 conntrack 형식, 또는 #112 이전의 `HPORT=` LOG 규칙과 그 LOG와 같은 컨테이너 포트에 걸린 DROP·ACCEPT) 체인 순서대로 저장된다. 패널이 시작할 때는 체인을 선언·비우지 않고, 저장된 규칙마다 `iptables -C`로 확인해 없는 것만 저장된 순서대로 끼워 넣는다 — 패널이 쓰지 않은 규칙(예: Proxmox 게스트 브리지용 `-i vmbr0 -o vmbr0 -j ACCEPT`)은 건드리지 않는다. 체인이 아직 없으면(Docker보다 먼저 시작) 빈 체인을 만든다. 이전 버전이 저장한 파일의 규칙도 같은 방식으로 한 번 복원되며, 다음 저장부터는 패널의 규칙만 남는다.

- **인증 필요**: 예

**Request Body:**
```json
{
  "port": 8080,
  "protocol": "tcp",
  "source": "192.168.1.0/24",
  "action": "drop"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `port` | number | 예 | 포트 (1–65535) |
| `protocol` | string | 아니오 | `tcp`(기본) \| `udp` |
| `source` | string | 아니오 | 소스 IP/CIDR |
| `action` | string | 아니오 | `drop`(기본) \| `accept` 등 |

**에러 응답:** `INVALID_PORT`(400), `INVALID_PROTOCOL`(400), `TOOL_NOT_INSTALLED`(503 iptables 없음).

---

### DELETE /api/v1/firewall/docker/rules/:number
`DOCKER-USER` 체인에서 줄 번호로 규칙 삭제.

- **인증 필요**: 예
- **Path**: `number` — `GET /firewall/docker`의 `rules[].number`

---

## Fail2ban API (`/api/v1/fail2ban`)

### GET /api/v1/fail2ban/status
Fail2ban 설치 및 실행 상태 확인.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "installed": true,
    "running": true,
    "version": "0.11.2"
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `installed` | boolean | fail2ban-client 바이너리 존재 여부 |
| `running` | boolean | fail2ban 서비스 실행 중 여부 (ping/pong 확인) |
| `version` | string | fail2ban 버전 (미설치 시 빈 문자열) |

---

### POST /api/v1/fail2ban/install
Fail2ban 패키지 설치 및 서비스 시작 (`apt-get install -y fail2ban` + `systemctl enable/start`). `apt-get update`는 `exec.AptUpdateForInstall`: 일부 저장소만 받지 못했으면(구독 없는 Proxmox enterprise 저장소의 401 등) 설치를 계속하고 `warnings`로 알린다. 시작 후 잠시(3초) 뒤에도 `systemctl is-active fail2ban`이 `active`여야 성공이다.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Fail2ban installed and started successfully",
    "install_output": "...",
    "start_output": "...",
    "warnings": [
      { "code": "APT_REPO_UNAUTHORIZED", "message": "repository https://enterprise.proxmox.com/debian/pve refused access (401)", "details": { "uri": "https://enterprise.proxmox.com/debian/pve" } }
    ]
  }
}
```

`warnings`는 받지 못한 저장소가 있을 때만 온다 (`APT_REPO_UNAUTHORIZED` / `APT_REPO_FAILED`, `details.uri`).

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `APT_UPDATE_ERROR` | 500 | apt-get update 실패 (일부 저장소만의 실패는 제외) |
| `FAIL2BAN_INSTALL_ERROR` | 500 | fail2ban 설치 실패 |
| `FAIL2BAN_START_ERROR` | 500 | 설치 성공했으나 서비스 시작 실패, 또는 시작 직후 멈춤 — 메시지에 journal 끝부분 |

---

### GET /api/v1/fail2ban/jails
전체 Fail2ban jail 목록 및 상태 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "jails": [
      {
        "name": "sshd",
        "enabled": true,
        "filter": "/var/log/auth.log",
        "banned_count": 1,
        "total_banned": 5,
        "max_retry": 5,
        "ban_time": "600",
        "find_time": "600",
        "banned_ips": ["192.168.1.100"]
      }
    ],
    "total": 1
  }
}
```

**Fail2banJail 객체 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `name` | string | jail 이름 (예: "sshd", "apache-auth") |
| `enabled` | boolean | 활성화 상태 (jail 목록에 존재하면 true) |
| `filter` | string | 모니터링 대상 로그 파일 경로 |
| `banned_count` | number | 현재 차단된 IP 수 |
| `total_banned` | number | 총 누적 차단 횟수 |
| `max_retry` | number | 최대 재시도 횟수 (이 횟수 초과 시 차단) |
| `ban_time` | string | 차단 시간 (초) |
| `find_time` | string | 감시 윈도우 시간 (초) |
| `banned_ips` | string[] | 현재 차단된 IP 주소 목록 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `FAIL2BAN_ERROR` | 500 | fail2ban-client 실행 실패 |

---

### GET /api/v1/fail2ban/jails/:name
특정 Fail2ban jail의 상세 정보 조회.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `name` | jail 이름 (허용 문자: `a-zA-Z0-9_-`) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "name": "sshd",
    "enabled": true,
    "filter": "/var/log/auth.log",
    "banned_count": 1,
    "total_banned": 5,
    "max_retry": 5,
    "ban_time": "600",
    "find_time": "600",
    "banned_ips": ["192.168.1.100"]
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_JAIL_NAME` | 400 | jail 이름 누락 |
| `INVALID_JAIL_NAME` | 400 | jail 이름에 허용되지 않는 문자 |
| `FAIL2BAN_JAIL_ERROR` | 500 | jail 상태 조회 실패 |

---

### POST /api/v1/fail2ban/jails/:name/enable
Fail2ban jail 시작 (활성화).

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `name` | jail 이름 (허용 문자: `a-zA-Z0-9_-`) |

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Jail sshd enabled successfully",
    "output": "..."
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_JAIL_NAME` | 400 | jail 이름 누락 |
| `INVALID_JAIL_NAME` | 400 | jail 이름에 허용되지 않는 문자 |
| `FAIL2BAN_ENABLE_ERROR` | 500 | jail 활성화 실패 |

---

### POST /api/v1/fail2ban/jails/:name/disable
Fail2ban jail 중지 (비활성화).

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `name` | jail 이름 (허용 문자: `a-zA-Z0-9_-`) |

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Jail sshd disabled successfully",
    "output": "..."
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_JAIL_NAME` | 400 | jail 이름 누락 |
| `INVALID_JAIL_NAME` | 400 | jail 이름에 허용되지 않는 문자 |
| `FAIL2BAN_DISABLE_ERROR` | 500 | jail 비활성화 실패 |

---

### POST /api/v1/fail2ban/jails/:name/unban
특정 jail에서 차단된 IP 해제.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `name` | jail 이름 (허용 문자: `a-zA-Z0-9_-`) |

**Request Body:**
```json
{
  "ip": "192.168.1.100"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `ip` | string | 예 | 차단 해제할 IPv4 또는 IPv6 주소 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "IP 192.168.1.100 unbanned from jail sshd",
    "output": "..."
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_JAIL_NAME` | 400 | jail 이름 누락 |
| `INVALID_JAIL_NAME` | 400 | jail 이름에 허용되지 않는 문자 |
| `INVALID_REQUEST` | 400 | 잘못된 요청 본문 |
| `MISSING_FIELDS` | 400 | IP 주소 누락 |
| `INVALID_IP` | 400 | 유효하지 않은 IP 주소 형식 |
| `FAIL2BAN_UNBAN_ERROR` | 500 | IP 차단 해제 실패 |

---

## 앱스토어 API (`/api/v1/appstore`)

### GET /api/v1/appstore/categories
앱스토어 카테고리 목록 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "id": "media",
      "name": { "ko": "미디어", "en": "Media" },
      "icon": "Film"
    }
  ]
}
```

---

### GET /api/v1/appstore/apps
앱 목록 조회. 카테고리별 필터링 가능.

- **인증 필요**: 예

**Query Parameters:**
| 이름 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `category` | string | X | 카테고리 ID로 필터링 |

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "id": "uptime-kuma",
      "name": "Uptime Kuma",
      "description": { "ko": "셀프 호스팅 모니터링 도구", "en": "Self-hosted monitoring tool" },
      "category": "monitoring",
      "version": "1",
      "website": "https://github.com/louislam/uptime-kuma",
      "source": "louislam/uptime-kuma",
      "ports": ["3001"],
      "env": [
        {
          "key": "PORT",
          "label": { "ko": "포트", "en": "Port" },
          "type": "number",
          "default": "3001",
          "required": true,
          "generate": ""
        }
      ],
      "installed": false,
      "stack_exists": true
    }
  ]
}
```

---

`stack_exists`는 스토어로 설치하지 않았지만 설치할 폴더에 compose 파일이 이미 있을 때만 `true`로 나옵니다(상세 응답도 같음). 이때 설치는 실패할 수밖에 없습니다.

### GET /api/v1/appstore/apps/:id
앱 상세 정보 + Compose YAML + README + 포트 상태 조회.

- **인증 필요**: 예
- **응답 추가 필드**: `compose`(docker-compose.yml), `readme`(브랜치 main/master/develop 자동 탐색), `readme_base_url`(README 상대 링크 기준), `port_status[]`(`{port, in_use, suggested}` — 선언 포트 및 env `type:"port"` 기본값의 사용 여부와 대체 포트 제안).

**Path Parameters:**
| 이름 | 설명 |
|------|------|
| `id` | 앱 ID (예: `uptime-kuma`) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "app": {
      "id": "uptime-kuma",
      "name": "Uptime Kuma",
      "description": { "ko": "...", "en": "..." },
      "category": "monitoring",
      "version": "1",
      "website": "...",
      "source": "...",
      "ports": ["3001"],
      "env": [{ "key": "PORT", "label": {"ko": "포트", "en": "Port"}, "type": "number", "default": "3001", "required": true, "generate": "" }],
      "installed": false
    },
    "compose": "version: '3'\nservices:\n  uptime-kuma:\n    image: louislam/uptime-kuma:1\n    ...",
    "installed": false
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `APP_NOT_FOUND` | 404 | 존재하지 않는 앱 ID |

---

### POST /api/v1/appstore/apps/:id/install
앱 설치 (Docker Compose 프로젝트로 배포).

- **인증 필요**: 예

**Path Parameters:**
| 이름 | 설명 |
|------|------|
| `id` | 앱 ID (예: `uptime-kuma`) |

**응답은 JSON이 아니라 SSE(`text/event-stream`) 스트림입니다.** 각 `data:` 라인은 `{stage, message, done, success}` (stage: `prepare`/`fetch` → `pull` → `start` → `done`). 거부 이벤트에는 `code`가 추가로 실립니다(아래 고급 모드).

**Request Body (심플 모드):** `{ "env": { "PORT": "3001", "PASSWORD": "my-secret" } }`

**Request Body (고급 모드):** `{ "advanced": true, "compose": "<yaml>", "env_raw": "<.env>", "password": "<재인증>", "acknowledge_risks": false }` — 비밀번호 bcrypt 재확인은 그대로이고, compose 안전성 검사는 두 단계입니다. `privileged`/host 네임스페이스/docker.sock 등 위험 패턴은 `"acknowledge_risks": true`로 승인하면 진행되고, 호스트 경로가 `/etc/sfpanel`, `/var/lib/sfpanel`, `/root/.ssh`, `/etc/sudoers.d` 이거나 그 하위인 바인드는 승인해도 거부됩니다. 거부는 스트림의 `{stage:"prepare", success:false, done:true}` 이벤트로 `Refused compose file: <findings>` 형태로 전달되며, 같은 이벤트의 `code` 필드가 `COMPOSE_RISKY`(승인으로 풀림) 또는 `COMPOSE_FORBIDDEN`(풀리지 않음)을 알려줍니다 — 클라이언트는 이 값으로 승인 대화상자를 띄울지 판단합니다. 요청 바디 1MB 캡.

**재인증 (고급 모드):** `password`는 로그인과 같은 계정으로 확인합니다 — 클러스터에서는 복제된 계정이 먼저입니다. 시도는 로그인과 같은 주소별 한도에 들어가서, 1분 안에 다섯 번 실패하면 그 주소는 5분 동안 `429`를 받습니다(로그인도 함께). 성공하면 한도가 초기화됩니다. 대상이 에이전트(`?node=<에이전트 ID>`)이면 에이전트에는 계정이 없으므로 요청을 받은 매니저가 확인하고, 비밀번호 없이 확인했다는 증명만 에이전트에 보냅니다(위 "`?node=`가 에이전트일 때"). 이때 아래 재인증 거부는 매니저가 답하며, 요청은 에이전트에 닿지 않습니다.

**배포 직전 재검사 (심플·고급 공통):** compose 파일과 `.env`를 쓴 뒤 `pull` 전에, 그리고 `pull`이 끝난 뒤 `up` 직전에 다시, `docker compose config`로 해석한 문서를 금지 계층으로 검사합니다(`pull`에 걸리는 몇 분 사이에 `PUT /docker/compose/:project/env`가 그 스택의 `.env`를 바꿀 수 있으므로). 저장 시점 검사는 `${UPLOAD_LOCATION}` 같은 텍스트만 보고, 심플 모드는 그 값을 비밀번호 재확인 없이 운영자가 정하기 때문입니다. 해석된 문서가 `/etc/sfpanel`, `/var/lib/sfpanel`, `/root/.ssh`, `/etc/sudoers.d`를 바인드하면 스테이징한 디렉터리를 정리하고 위 고급 모드와 같은 모양의 `{stage:"prepare", success:false, done:true}` 이벤트(`code`는 `COMPOSE_FORBIDDEN`)로 스트림을 끝냅니다. 설정을 해석할 수 없거나 해석된 문서를 읽을 수 없으면 무엇을 바인드하는지 모르므로 같은 방식으로 거부합니다(`code`는 `COMPOSE_ERROR`, 메시지에 compose의 이유). `config`가 해석하지 못하는 문서는 `up`도 올리지 못하므로 정상적인 설치가 잃는 것은 없습니다.

**스트림 종료/에러** (스트림 시작 전 사전 검사):
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_ID` | 400 | 잘못된 앱 ID |
| `INVALID_BODY` | 400 | 본문이 JSON이 아니거나 1MB 초과, 또는 심플 모드 `env` 값에 줄바꿈 |
| `MISSING_FIELDS` | 400 | 고급 모드인데 `password`가 비어 있음 |
| `INVALID_PASSWORD` | 403 | 고급 모드의 `password`가 틀림 |
| `INVALID_CREDENTIALS` | 403 | 고급 모드 재인증을 할 수 없음(세션 사용자의 계정을 읽지 못함 등). 에이전트에서는 매니저의 증명이 없거나 맞지 않음 |
| `RATE_LIMITED` | 429 | 이 주소에서 1분 안에 재인증·로그인이 다섯 번 실패함 — 5분 동안 |
| `NOT_FOUND` | 404 | 존재하지 않는 앱 |
| `PORT_CONFLICT` | 409 | 선언 포트가 이미 사용 중 |
| `CONTAINER_CONFLICT` | 409 | 컨테이너 이름 충돌 |
| `APPSTORE_ERROR` | 500 | 고급 검증 실패 등 |
(스트림 시작 후 실패는 `{stage:"...",success:false}` 이벤트로 전달)

---

### GET /api/v1/appstore/installed
설치된 앱 목록 조회.

- **인증 필요**: 예

**Response (200):** `data`는 평탄(flat)한 설치 기록 배열 (`settings.appstore_installed_<id>` 기반):
```json
{
  "success": true,
  "data": [
    {
      "id": "uptime-kuma",
      "version": "1",
      "installed_at": "2026-03-10T12:00:00Z",
      "name": "Uptime Kuma",
      "description": "...",
      "icon": "..."
    }
  ]
}
```

---

### POST /api/v1/appstore/refresh
앱스토어 캐시 갱신 (GitHub 레포에서 최신 앱 목록 다시 로드).

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "앱스토어 캐시가 갱신되었습니다",
    "apps": 8,
    "categories": 5,
    "stale": false
  }
}
```

`stale: true`면 카탈로그를 새로 받지 못해 가지고 있던 것을 계속 씁니다.

---

## 시스템 관리 API (`/api/v1/system`)

### GET /api/v1/system/update-check
GitHub 릴리즈 API에서 최신 버전 확인.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "current_version": "0.5.5",
    "latest_version": "0.5.6",
    "update_available": true,
    "release_notes": "## 변경사항\n- ...",
    "published_at": "2026-03-15T10:00:00Z"
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `current_version` | string | 현재 설치된 버전 |
| `latest_version` | string | GitHub 최신 릴리즈 버전 |
| `update_available` | boolean | 업데이트 가능 여부 |
| `release_notes` | string | 릴리즈 노트 (Markdown) |
| `published_at` | string | 릴리즈 일시 (ISO 8601) |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `UPDATE_CHECK_FAILED` | 502 | GitHub API 요청 실패 |

---

### POST /api/v1/system/update
최신 버전 다운로드 및 바이너리 교체. SSE(Server-Sent Events)로 진행 상황 실시간 스트리밍. 체크섬(SHA-256) 검증 포함.

- **인증 필요**: 예
- **응답 형식**: `text/event-stream` (표준 JSON 응답이 아님)

**Request Body (선택):** 클러스터 업데이트(`POST /api/v1/cluster/update`)가 노드마다 보내는 본문입니다. 리더가 한 번 조회한 릴리스를 그대로 설치하게 해서, 노드가 GitHub API를 따로 부르지 않습니다. 본문이 없거나 `release`가 없으면 노드가 최신 릴리스를 직접 조회합니다.
```json
{
  "release": {
    "tag_name": "v1.2.3",
    "assets": [
      {
        "name": "sfpanel_1.2.3_linux_amd64.tar.gz",
        "browser_download_url": "https://github.com/svrforum/SFPanel/releases/download/v1.2.3/sfpanel_1.2.3_linux_amd64.tar.gz"
      },
      {
        "name": "checksums.txt",
        "browser_download_url": "https://github.com/svrforum/SFPanel/releases/download/v1.2.3/checksums.txt"
      },
      {
        "name": "checksums.txt.sigstore.json",
        "browser_download_url": "https://github.com/svrforum/SFPanel/releases/download/v1.2.3/checksums.txt.sigstore.json"
      }
    ]
  }
}
```

`assets`는 GitHub의 최신 릴리스 응답에 있는 자산 목록 그대로입니다(위는 일부). 노드는 받은 릴리스의 모양만 확인합니다: 본문이 64 KiB 이하이고, 태그가 버전 모양이며, 모든 자산의 주소가 정확히 `https://github.com/svrforum/SFPanel/releases/download/<tag_name>/<name>`이어야 합니다(`name`에 `/`·`\` 불가). 맞지 않으면 스트림 전에 `400 UPDATE_FAILED`로 거부하고, 메시지가 이유를 말합니다. 무엇을 설치할지는 본문이 없을 때와 같이 체크섬, 그 서명, 하향 금지가 정합니다.

**Response:** SSE 스트림 (각 이벤트는 JSON)
```
data: {"step":"downloading","message":"Downloading v0.5.6 (amd64)..."}

data: {"step":"verifying","message":"Downloading checksums..."}

data: {"step":"extracting","message":"Extracting binary..."}

data: {"step":"replacing","message":"Replacing binary..."}

data: {"step":"restarting","message":"Restarting service..."}

data: {"step":"complete","message":"Updated to v0.5.6. Restarting..."}
```

에러 발생 시 `step`이 `"error"`인 이벤트가 전송됩니다. 다른 노드로 중계된 스트림이 도중에 끊기면 중계하는 매니저가 `step` 없는 `event: error` / `data: {"message":"upstream stream interrupted"}`를 보냅니다.

이미 최신 릴리스인 노드는 스트림 없이 `200 {"success":true,"data":{"status":"up_to_date"}}`(JSON)로 답합니다.

**스트림 전 에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `UPDATE_IN_PROGRESS` | 409 | 이 노드에서 다른 업데이트가 진행 중 |
| `CLUSTER_QUORUM` | 409 | 클러스터 모드에서 이 노드가 내려가면 남는 투표자가 정족수를 이루지 못함. 메시지가 남는 투표자 수와 정족수를 말합니다. `?force=true`로 오버라이드(클러스터 업데이트는 노드마다 이것을 붙입니다) |
| `UPDATE_DOWNGRADE_BLOCKED` | 409 | 받은 릴리스가 지금 버전보다 오래됨 |
| `UPDATE_FAILED` | 400 / 500 / 502 | 본문의 릴리스 모양이 틀림(400), 릴리스 조회·파싱 실패(502·500), 버전 비교 불가(502) |

---

### POST /api/v1/system/backup
시스템 설정 백업 파일 다운로드 (tar.gz 아카이브). DB, 설정 파일, Docker Compose 프로젝트 파일 포함.

- **인증 필요**: 예
- **응답 형식**: `application/gzip` (표준 JSON 응답이 아님)

**Response:** 바이너리 tar.gz 파일 (`Content-Disposition: attachment; filename=sfpanel-backup-20260317-120000.tar.gz`)

**아카이브 내용:**
| 파일 | 설명 |
|------|------|
| `sfpanel.db` | SQLite 데이터베이스 |
| `config.yaml` | 서버 설정 파일 |
| `compose/<project>/<file>` | Docker Compose 프로젝트 파일 (docker-compose.yml, .env 등) |

---

### POST /api/v1/system/restore
백업 파일로 시스템 설정 복원. multipart/form-data로 tar.gz 파일 업로드. 복원 후 서비스 자동 재시작.

- **인증 필요**: 예
- **Content-Type**: `multipart/form-data`

**Form Fields:**
| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `backup` | File | 예 | 백업 tar.gz 파일 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Backup restored. Service restarting...",
    "saved": "sfpanel-backup-20261225-010203.tar.gz",
    "not_restored": []
  }
}
```

확인을 모두 통과한 뒤, 살아 있는 파일을 바꾸기 전에 지금 상태를 보통 백업(`backups/`)으로 먼저 남기고 그 이름을 `saved`로 답합니다. 남기지 못하면 아무것도 바꾸지 않고 409 `RESTORE_SAVE_FIRST_FAILED`로 멈추며, `?save_first=0`으로 다시 부르면 남기지 않고 복원합니다. 복원은 새로 들어가는 데이터베이스의 감사 기록에 남습니다.

`not_restored`는 쓰지 못한 스택 파일(`<스택>/<파일>`)입니다. 데이터베이스와 설정은 이미 복원된 뒤이므로 복원 자체는 성공입니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `RESTORE_FAILED` | 400 | 백업 파일 미제공, 유효하지 않은 gzip/tar, sfpanel.db 누락 |
| `RESTORE_MANAGER_BACKUP_ON_AGENT` | 400 | 에이전트에 클러스터 매니저의 백업 — 클러스터의 관리자 계정과 JWT 키가 들어 있어 에이전트가 가지면 안 됩니다. 아카이브는 온전하며 매니저에서 복원합니다. 아카이브를 다 받은 뒤 아무 파일도 바꾸기 전에 거부합니다 |
| `RESTORE_AGENT_BACKUP_ON_MANAGER` | 400 | 매니저나 단독 패널에 에이전트의 백업 — 그 설정은 이 서버를 그 에이전트로 띄우는데, 그 에이전트만 가진 키가 없습니다. 그 에이전트에서 복원합니다 |
| `RESTORE_OTHER_SERVERS_BACKUP` | 400 | 클러스터에 든 매니저에 다른 매니저의 백업(`details.name`) — 그 서버의 ID·이름·주소로 켜지게 됩니다. 클러스터에 들지 않은 서버에는 복원합니다(잃어버린 매니저를 되살리는 길) |
| `RESTORE_SAVE_FIRST_FAILED` | 409 | 지금 상태를 먼저 백업하지 못함(`details.reason`). 아무것도 바뀌지 않았음 |
| `RESTORE_FAILED` | 500 | DB 또는 설정 파일 복원 실패 |

`POST /api/v1/system/restore/file`(서버에 있는 아카이브로 복원)도 같은 복원을 거치므로 같은 코드로 거부합니다.

---

### GET /api/v1/system/backup/schedule
예약 로컬 백업 설정 + 디스크에 저장된 아카이브 목록 조회 (v0.26.0+). 백그라운드 러너가 10분마다 점검하고 due 시 타임스탬프 `tar.gz`(DB + config + compose 파일)를 DB 옆 `backups/` 디렉토리에 기록, 보관 한도(retention)로 prune.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "schedule": {
      "enabled": true,
      "interval_hours": 24,
      "retention": 7,
      "last_run": "2026-06-03T02:00:00Z",
      "last_status": "success",
      "last_error": ""
    },
    "files": [
      { "name": "sfpanel-backup-20260603-020000.tar.gz", "size": 1048576, "mod_time": "2026-06-03T02:00:00Z" }
    ]
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `schedule.enabled` | boolean | 예약 백업 활성화 여부 |
| `schedule.interval_hours` | number | 백업 주기 (시간) |
| `schedule.retention` | number | 보관할 아카이브 수 |
| `schedule.last_run` | string\|null | 마지막 실행 시각 |
| `schedule.last_status` | string | 마지막 실행 상태 |
| `schedule.last_error` | string | 마지막 실행 오류 (있으면) |
| `files[]` | array | `{name, size, mod_time}` 아카이브 목록 |
| `dir` | string | 아카이브를 두는 폴더 (v0.113.0+) |

---

### PUT /api/v1/system/backup/schedule
예약 백업 설정 변경.

- **인증 필요**: 예

**Request Body:**
```json
{
  "enabled": true,
  "interval_hours": 24,
  "retention": 7
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `enabled` | boolean | 예 | 예약 백업 활성화 여부 |
| `interval_hours` | number | 예 | 주기 (1–168) |
| `retention` | number | 예 | 보관 수 (1–100) |

**Response (200):** `{ "message": "backup schedule updated" }`

**에러 응답:** `INVALID_BODY`(400), `INVALID_VALUE`(400 범위 초과).

---

### POST /api/v1/system/backup/schedule/run
즉시 백업 실행 (설정된 retention 적용).

- **인증 필요**: 예
- **Request Body:** 없음 (빈 POST)

**Response (200):** `{ "message": "backup created", "name": "sfpanel-backup-...tar.gz" }`

---

### GET /api/v1/system/backup/files/download
저장된 아카이브를 이름으로 다운로드 (`Content-Disposition: attachment`).

- **인증 필요**: 예
- **쿼리 파라미터**: `name` — 아카이브 파일명 (traversal 방지 패턴 검증)

**에러 응답:** `INVALID_NAME`(400), `NOT_FOUND`(404).

---

### DELETE /api/v1/system/backup/files
저장된 아카이브를 이름으로 삭제.

- **인증 필요**: 예
- **쿼리 파라미터**: `name` — 아카이브 파일명 (패턴 검증)

**Response (200):** `{ "message": "backup deleted", "name": "..." }`

**에러 응답:** `INVALID_NAME`(400), `NOT_FOUND`(404).

---

## 시스템 튜닝 API (`/api/v1/system/tuning`)

커널 파라미터(sysctl) 튜닝 관리. 시스템 사양(CPU, RAM)에 따라 동적으로 최적 값을 추천하며, 적용 후 60초 이내 확인하지 않으면 자동 롤백됩니다.

### GET /api/v1/system/tuning
현재 sysctl 값과 추천 값 비교. 카테고리별(network, memory, filesystem, security) 파라미터 목록 반환.

- **인증 필요**: 예

Proxmox VE 호스트에서는 하이퍼바이저에 맞춰 추천합니다.
- **`managed`(현재 값만 표시):** Proxmox가 정하는 `net.ipv4.ip_forward`, `net.bridge.bridge-nf-call-*`, conntrack 값과, Proxmox·systemd가 게스트에 맞춰 올려 두는 `fs.inotify.*`, `fs.aio-max-nr`, `vm.max_map_count`, `kernel.pid_max`, `fs.file-max`. Proxmox는 `/usr/lib/sysctl.d/10-pve.conf`로 bridge-nf-call-*를 끄고, 필요하면 Proxmox 방화벽이 직접 켭니다.
- **추천하지 않는 값:** `rp_filter`(EVPN exit node가 여럿인 SDN은 꺼야 함), `bpf_jit_harden`, `vm.dirty_*`(ZFS는 자체 쓰기 한도를 쓰고 게스트 디스크는 호스트 페이지 캐시를 거치지 않음), `vm.vfs_cache_pressure`, `tcp_fastopen`, `tcp_no_metrics_save`, `ip_local_port_range`. conntrack 카테고리도 없습니다.
- **값이 다른 것:** `kernel.kptr_restrict`는 2 대신 1(root의 perf·bpftrace 유지).
- **패널 파일 정리:** 위 값들은 apply로 쓰지 않고, 패널 설정 파일에 남아 있던 값도 다음 apply 때 뺍니다.
- **`advisories`(sysctl 밖 경고):** Proxmox 관리 가이드가 경고하는 두 경우를 알립니다. `swap_on_zvol`(`detail`에 장치)은 zvol 위 스왑으로, 백업 때 서버를 멈추게 할 수 있습니다. `zfs_arc_unlimited`는 `zfs_arc_max=0`으로, OpenZFS 2.3부터 ARC가 메모리 대부분까지 커집니다.

다른 호스트에서 `managed`와 `advisories`는 빈 배열입니다.

**운영자 파일:** 모든 호스트에서, 운영자가 직접 둔 sysctl 파일(`/etc/sysctl.d/*.conf` 중 패키지가 소유하지 않는 것과 `/etc/sysctl.conf`)이 정한 키는 추천·apply에서 빼고 `operator` 배열에 `{key, current, value, file, description}`으로 보여 줍니다. 패널 설정 파일에 같은 키가 남아 있으면 다음 apply 때 뺍니다. 패널 파일이 그 파일보다 뒤에 읽히면 운영자 값을 덮어쓰고, 앞에 읽히면 재부팅 때 운영자 값으로 돌아가기 때문입니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "managed": [],
    "operator": [],
    "advisories": [],
    "categories": [
      {
        "name": "network",
        "benefit": "benefit_network",
        "caution": "caution_network",
        "params": [
          {
            "key": "net.core.default_qdisc",
            "current": "pfifo_fast",
            "recommended": "fq",
            "description": "Fair Queue scheduler — paces the host's own TCP flows (BBR paces by itself since Linux 4.20)",
            "applied": false
          }
        ],
        "applied": 0,
        "total": 16
      }
    ],
    "total_params": 37,
    "applied": 0,
    "pending_rollback": false,
    "rollback_remaining": 0,
    "system_info": {
      "cpu_cores": 4,
      "total_ram": 8388608000,
      "kernel": "6.17.0-14-generic"
    }
  }
}
```

**카테고리:**
| 이름 | 설명 | 파라미터 수 |
|------|------|------------|
| `network` | 네트워크 버퍼, TCP 최적화, BBR 등 | 16 |
| `memory` | swappiness, dirty ratio, cache pressure 등 | 5 |
| `filesystem` | file-max, inotify, aio 등 | 4 |
| `security` | SYN cookies, rp_filter, ICMP 보호 등 | 12 |

**TuningParam 객체 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `key` | string | sysctl 키 (예: "net.core.default_qdisc") |
| `current` | string | 현재 시스템 값 |
| `recommended` | string | SFPanel 추천 값 (시스템 사양 기반) |
| `description` | string | 파라미터 설명 (영문) |
| `applied` | boolean | SFPanel 설정 파일에 이 키가 포함되어 있는지 여부 |

---

### POST /api/v1/system/tuning/apply
추천 sysctl 값을 적용. 적용 후 60초 이내에 `/system/tuning/confirm`을 호출하지 않으면 자동 롤백.

- **인증 필요**: 예

**Request Body:**
```json
{
  "categories": ["network", "memory"]
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `categories` | string[] | 아니오 | 적용할 카테고리 목록. 비어있으면 전체 적용 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Tuning applied — confirm within 60 seconds or changes will be rolled back",
    "output": "net.core.default_qdisc = fq\n...",
    "timeout": 60
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `TUNING_ERROR` | 500 | sysctl 설정 적용 실패 |

---

### POST /api/v1/system/tuning/confirm
적용된 튜닝 변경사항을 확인하고 영구 저장. 롤백 타이머를 취소합니다.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Tuning confirmed and saved permanently"
  }
}
```

대기 중인 변경사항이 없으면(60초가 지나 이미 롤백됐거나 다른 탭에서 확인한 뒤) **409 `TUNING_NOT_PENDING`**.

---

### POST /api/v1/system/tuning/reset
SFPanel 튜닝 설정 파일(`/etc/sysctl.d/99-sfpanel-tuning.conf`)을 삭제하고 시스템 기본값으로 복원.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Tuning reset to system defaults"
  }
}
```

설정 파일이 없을 경우:
```json
{
  "success": true,
  "data": {
    "message": "No tuning configuration to reset"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `TUNING_ERROR` | 500 | 설정 파일 삭제 실패 |

---

## 감사 로그 API (`/api/v1/audit`)

API 요청 기록을 조회하고 관리합니다. 감사 로그는 인증된 모든 API 요청에 대해 자동 기록됩니다.

### GET /api/v1/audit/logs
감사 로그 목록 조회 (최신순 정렬, 페이지네이션 지원).

- **인증 필요**: 예

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 기본값 | 설명 |
|----------|------|------|--------|------|
| `page` | number | 아니오 | `1` | 페이지 번호 (1부터 시작) |
| `limit` | number | 아니오 | `50` | 페이지당 항목 수 (최대 100) |
| `kind` | string | 아니오 | — | `auth`(로그인과 계정), `shell`(열린 셸), `change`(그 밖의 변경) (v0.113.0+) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "logs": [
      {
        "id": 1234,
        "username": "admin",
        "method": "POST",
        "path": "/api/v1/docker/containers/abc123/restart",
        "status": 200,
        "ip": "192.168.1.10",
        "node_id": "",
        "created_at": "2026-03-17T10:30:00Z"
      }
    ],
    "total": 5000
  }
}
```

**AuditLogEntry 객체 필드:**
| 필드 | 타입 | 설명 |
|------|------|------|
| `id` | number | 로그 항목 ID |
| `username` | string | 요청한 사용자명 |
| `method` | string | HTTP 메서드 (GET, POST, PUT, DELETE, PATCH) |
| `path` | string | 요청 경로 |
| `status` | number | HTTP 응답 상태 코드 |
| `ip` | string | 클라이언트 IP 주소 |
| `node_id` | string | 클러스터 노드 ID (클러스터 미사용 시 빈 문자열) |
| `protected` | bool | 보호 행(tombstone 등) 여부 — wipe에서 제외 |
| `created_at` | string | 기록 일시 (ISO 8601) |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `DB_ERROR` | 500 | 데이터베이스 조회 실패 |

---

### DELETE /api/v1/audit/logs
감사 로그 삭제 (범위 지정 + tombstone 기록).

- **인증 필요**: 예
- **쿼리 파라미터** (택일, 둘 다 지정 시 400 `INVALID_VALUE`): `days=N`(N일 이전 삭제) | `before=ISO8601|YYYY-MM-DD`(해당 시점 이전 삭제). 미지정 시 보호되지 않은 전체 삭제.
- **동작**: 삭제 전 `protected=1` tombstone 행을 먼저 INSERT(수행자/IP/노드/삭제 건수)한 뒤 `DELETE … WHERE protected=0 [+ 날짜필터]`를 같은 트랜잭션으로 실행 — tombstone·보호 행은 면역.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Audit logs cleared",
    "deleted": 0,
    "tombstone_id": 0
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `DB_ERROR` | 500 | 데이터베이스 삭제 실패 |

---

## 헬스체크 API

### GET /api/v1/health
서버 상태 확인.

- **인증 필요**: 아니오 (공개 엔드포인트)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "status": "ok"
  }
}
```

---

## 패키지 관리 — Node.js API (`/api/v1/packages`)

### GET /api/v1/packages/node-status
Node.js 및 NVM(Node Version Manager) 설치 상태 확인.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "installed": true,
    "version": "v22.12.0",
    "nvm_installed": true,
    "npm_version": "10.9.0"
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `installed` | boolean | Node.js 설치 여부 |
| `version` | string | Node.js 버전 (미설치 시 빈 문자열) |
| `nvm_installed` | boolean | NVM 설치 여부 |
| `npm_version` | string | npm 버전 (미설치 시 빈 문자열) |

---

### POST /api/v1/packages/install-node
NVM을 통해 Node.js LTS 설치. NVM이 없으면 먼저 설치. SSE(Server-Sent Events)로 진행 상황 스트리밍.

- **인증 필요**: 예
- **응답 형식**: `text/event-stream` (표준 JSON 응답이 아님)

**Response:** SSE 스트림
```
data: >>> Installing NVM (Node Version Manager) ...

data: >>> Installing Node.js LTS via NVM ...

data: >>> Creating symlinks in /usr/local/bin ...

data: >>> Node.js installation completed successfully!

data: [DONE]
```

---

### GET /api/v1/packages/node-versions
NVM으로 설치된 Node.js 버전 목록 및 활성 버전 조회.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "versions": [
      {
        "version": "v20.18.0",
        "active": false,
        "lts": true
      },
      {
        "version": "v22.12.0",
        "active": true,
        "lts": true
      }
    ],
    "current": "v22.12.0",
    "remote_lts": ["v18.20.5", "v20.18.0", "v22.12.0"]
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `versions` | array | 설치된 버전 목록 |
| `current` | string | 현재 활성 버전 |
| `remote_lts` | string[] | 원격 LTS 최신 버전 목록 (최대 5개) |

---

### POST /api/v1/packages/node-switch
활성 Node.js 버전 전환. `/usr/local/bin` 심볼릭 링크도 함께 업데이트.

- **인증 필요**: 예

**Request Body:**
```json
{
  "version": "v20.18.0"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `version` | string | 예 | 전환할 버전 (예: "v20.18.0", "20") |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "switched": "v20.18.0",
    "output": "Now using node v20.18.0 (npm v10.8.2)"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_BODY` | 400 | version 누락 또는 형식 오류 |
| `COMMAND_FAILED` | 500 | NVM 미설치 또는 버전 전환 실패 |

---

### POST /api/v1/packages/node-install-version
특정 Node.js 버전 설치. SSE(Server-Sent Events)로 진행 상황 스트리밍.

- **인증 필요**: 예
- **응답 형식**: `text/event-stream` (표준 JSON 응답이 아님)

**Request Body:**
```json
{
  "version": "v18.20.5"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `version` | string | 예 | 설치할 버전 (예: "v18.20.5", "18") |

**Response:** SSE 스트림
```
data: >>> Installing Node.js v18.20.5 ...

data: Downloading and installing node v18.20.5...

data: >>> Node.js v18.20.5 installed successfully!

data: [DONE]
```

---

### POST /api/v1/packages/node-uninstall-version
특정 Node.js 버전 삭제.

- **인증 필요**: 예

**Request Body:**
```json
{
  "version": "v18.20.5"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `version` | string | 예 | 삭제할 버전 (예: "v18.20.5") |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "removed": "v18.20.5",
    "output": "Uninstalled node v18.20.5"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_BODY` | 400 | version 누락 또는 형식 오류 |
| `COMMAND_FAILED` | 500 | NVM 미설치 또는 삭제 실패 |

---

## AI 워크스페이스 API (`/api/v1/ai`)

Claude Code · Codex · Gemini CLI를 패널이 관리하는 tmux 세션으로 실행하고, 계정별 설치 상태를 조회한다. 모든 라우트는 노드 로컬이며 `?node=`로 다른 노드를 지정한다. v0.73.0에서 `/packages/{claude,codex,gemini}-status`·`/packages/install-{claude,codex,gemini}`를 대체했다. 세션은 **프로파일**(도구가 설정과 자격증명을 두는 디렉터리) 하나를 골라 실행한다 — `/ai/profiles` 세 라우트가 그 목록·생성·삭제를 담당한다. 세션마다 **실행 옵션**(이어서 하기·승인 방식·샌드박스·위험 플래그·모델·추가 인자)도 고를 수 있다 — 새 라우트는 없고 `POST /ai/sessions`의 `launch` 객체 하나로 받으며, 고른 값이 행에 남아 `rerun`·`restart`가 그대로 재현한다.

### GET /api/v1/ai/tools
선택한 계정의 로그인 셸 기준 CLI 상태. `?user=` 생략 시 패널 계정.

- **인증 필요**: 예
- **Query**: `user` — 실행 계정 (허용 목록: 패널 계정 + uid ≥ 1000 로그인 계정)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "tmux": { "installed": true, "version": "3.6a", "supported": true, "min_version": "3.2" },
    "systemd_run": true,
    "accounts": ["root", "<user>"],
    "panel_account": "root",
    "account": "root",
    "tools": {
      "claude": { "installed": true, "version": "2.1.92 (Claude Code)", "path": "/root/.local/bin/claude", "latest": "2.1.270", "update_available": true, "logged_in": false },
      "codex":  { "installed": true, "version": "codex-cli 0.141.0", "path": "/usr/bin/codex", "latest": "0.154.0", "update_available": true, "logged_in": false },
      "gemini": { "installed": false, "version": "", "path": "", "latest": "0.59.0", "update_available": false, "logged_in": false }
    },
    "touch_scroll": true,
    "touch_history": true,
    "attach_latest": true,
    "attach_visible": true,
    "session_uploads": true
  }
}
```

| 필드 | 설명 |
|------|------|
| `tools.*.version` | 그 계정의 대화형 로그인 셸(`bash -lic`, `~/.local/bin`이 있으면 PATH 맨 앞에 둔 뒤)이 실제로 실행하는 바이너리의 버전 — 세션이 띄우는 것과 같은 셸이어야 카드와 세션이 어긋나지 않는다 (계정·도구별 10분 캐시, 설치/업데이트 시 무효화) |
| `tools.*.latest` | Claude: `downloads.claude.ai/claude-code-releases/latest`, Codex/Gemini: npm 레지스트리. 1시간 캐시, 실패 시 `""` |
| `tools.*.logged_in` | 계정 홈의 자격증명 파일 존재 여부 (힌트) |
| `tmux.supported` | `tmux -V`가 `min_version`(3.2) 이상인지. 설치돼 있으나 낮으면 세션 생성/재시작이 `TMUX_MISSING`(503)으로 거절되고 배너가 업그레이드를 안내한다. 버전을 읽지 못하면 `true`(막지 않음). `tmux -V` 결과는 10분 캐시 |
| `systemd_run` | 다음 spawn이 서버 폼(transient 서비스)을 쓸 수 있는지 = 패널이 root **그리고** 호스트에 `systemd-run`이 있음. 세션의 `persistence`와 같은 판정이며, `false`면 페이지 배너가 탭의 `process` 표시를 설명한다 |
| `touch_scroll` | attach가 tmux에 터치 스크롤을 묶는지(websocket-spec §7 터치 스크롤). 페이지는 `true`일 때만 손가락이 지난 줄마다 `Shift 휠 보고 + 휠 보고` 쌍을 보낸다 — 묶지 않는 예전 패널에서는 프로그램이 한 줄에 휠 보고 두 개를 받는다 |
| `touch_history` | `GET /ai/sessions/:id/scrollback`이 있는지. 폰의 기록 보기는 `touch_scroll`과 이것이 모두 `true`일 때만 사본을 요청하고, 아니면 손가락을 줄 단위로 tmux에 보낸다. 데스크톱을 포함해 검색도 이 사본에서 찾는다 |
| `attach_latest` | attach가 `{"type":"latest"}` 프레임을 받아 tmux 복사 모드에서 나오는지(websocket-spec §7 최신 출력). 페이지는 `true`일 때만 보낸다 — 모르는 예전 패널은 그 프레임을 세션에 글자로 써 넣는다 |
| `attach_visible` | attach가 `{"type":"visible","on":true\|false}` 프레임을 받아 누가 그 세션을 보고 있는지 아는지(websocket-spec §7 보고 있음). `attach_latest`와 같은 이유로 `true`일 때만 보낸다 |
| `session_uploads` | `POST /ai/sessions/:id/upload`이 있는지. 페이지는 `true`일 때만 첨부(작성창의 첨부 버튼, 이미지 붙여넣기, 터미널에 파일 끌어놓기)를 내놓는다 |

| 코드 | HTTP | 조건 |
|------|------|------|
| `INVALID_ACCOUNT` | 400 | `user`가 허용 목록에 없음 |

---

### POST /api/v1/ai/tools/:tool/install-stream · /update-stream
CLI 설치/업데이트. Claude는 공식 `install.sh`(항상 최신), Codex/Gemini는 `npm install -g <pkg>@latest`. SSE 평문 라인 + `[DONE]`.

Codex/Gemini가 쓰는 npm:
- 패널 PATH에 모든 계정이 쓰는 시스템 npm(배포판·NodeSource, `/usr` 아래)이 있으면 그것으로 시스템 전역에 설치합니다.
- 없으면 계정 자신의 Node.js로 그 계정 권한으로 설치합니다. `~/.nvm`이 있으면 그 nvm을 쓰고, 기본값이 설치되지 않은 버전을 가리키면 LTS를 설치해 기본값을 그 버전으로 고정합니다. nvm이 없으면 로그인 셸이 찾는 npm을 쓰고, 그것도 없으면 nvm 설치 스크립트(`SFPANEL_NVM_INSTALLER_SHA256`으로 고정 가능)와 Node.js LTS를 먼저 설치합니다.
- 설치 뒤 계정의 로그인 셸에서 도구가 보이지 않으면 `ERROR:` 줄로 실패를 알립니다.

- **인증 필요**: 예
- **Path**: `tool` ∈ `claude` · `codex` · `gemini`
- **Query**: `user` — Claude는 이 계정으로 실행(`~/.local/bin`에 설치); npm 패키지는 시스템 npm이면 시스템 전역, 아니면 이 계정의 Node.js
- **응답 형식**: `text/event-stream`

| 코드 | HTTP | 조건 |
|------|------|------|
| `INVALID_TOOL` | 400 | `shell`이거나 알 수 없는 도구 (스트림 시작 전 JSON 응답) |
| `INVALID_ACCOUNT` | 400 | `user`가 허용 목록에 없음 |

---

### GET /api/v1/ai/profiles
한 계정·도구의 **프로파일** 목록. 프로파일은 도구가 설정과 자격증명을 두는 디렉터리 하나이고, 세션마다 고른다 — 각 CLI는 설정 디렉터리 한 곳에 자격증명 한 벌만 두므로, 같은 CLI로 계정을 여러 개(개인/업무 OpenAI, 고객사별 Anthropic) 쓰는 방법은 그 디렉터리를 갈아끼우는 것뿐이다.

- **인증 필요**: 예
- **Query**: `user` — 실행 계정 (생략 시 패널 계정) · `tool` — `claude` 또는 `codex`

**Response (200):**
```json
{
  "success": true,
  "data": {
    "tool": "codex",
    "account": "root",
    "profiles": [
      { "name": "",     "default": true,  "path": "/root/.codex",                 "logged_in": true,  "last_used_at": "2026-09-16T04:10:00Z" },
      { "name": "work", "default": false, "path": "/root/.sfpanel-ai/codex/work", "logged_in": false }
    ]
  }
}
```

| 필드 | 설명 |
|------|------|
| `name` | 프로파일 이름 = 디렉터리 이름. 빈 문자열은 기본 프로파일 |
| `default` | 기본 프로파일 = 도구 자신의 디렉터리(`~/.codex`·`~/.claude`)이며 패널이 만들지도 지우지도 않는다. 이 프로파일로 만든 세션은 환경변수를 **하나도** 설정하지 않으므로 프로파일이 없던 v0.73.0과 동작이 같다 (마이그레이션 37 이전의 모든 행이 이미 이것이다) |
| `path` | 그 프로파일의 디렉터리. 기본이 아니면 항상 `<계정 홈>/.sfpanel-ai/<도구>/<이름>` — 경로는 패널이 소유하고 클라이언트는 이름만 보낸다. `/tmp` 아래가 아닌 이유: Codex가 임시 디렉터리에 헬퍼 바이너리 만들기를 거부한다 |
| `logged_in` | 그 디렉터리에 도구의 자격증명 파일(Codex `auth.json`, Claude Code `.credentials.json`)이 있는지. **존재 여부만** 보는 힌트 — 패널은 자격증명 파일을 열지도 읽지도 복사하지도 않으며, 만료된 토큰도 파일은 남긴다 |
| `last_used_at` | 그 (계정, 도구, 프로파일)로 만든 세션 중 가장 최근 `created_at`. 쓴 적이 없으면 필드 없음 |

목록은 기본 프로파일이 먼저, 그다음 `.sfpanel-ai/<도구>/` 아래 디렉터리가 이름 순. 디렉터리가 아닌 항목은 건너뛴다 — 심링크도 포함해서(따라가지 않고 링크 자신을 본다), 패널이 만들 수 없는 이름의 디렉터리도.

프로파일을 지원하지 않는 도구는 빈 목록이 아니라 `INVALID_TOOL`로 거절한다 — UI가 동작할 수 없는 선택기를 그리지 않게. `gemini`는 설정 디렉터리 override를 검증한 바 없고, `shell`은 도구를 실행하지 않는다.

| 코드 | HTTP | 조건 |
|------|------|------|
| `INVALID_ACCOUNT` | 400 | `user`가 허용 목록에 없음 |
| `INVALID_TOOL` | 400 | `claude`·`codex` 외 |
| `INTERNAL_ERROR` | 500 | 프로파일 루트를 읽을 수 없음, 또는 마지막 사용 시점(`ai_sessions` 질의)을 읽을 수 없음 |

---

### POST /api/v1/ai/profiles
프로파일 생성 = **빈 디렉터리 하나**를 만드는 것, 그것뿐이다. 로그인은 세션 안에서 CLI 자신의 흐름으로 하고, 패널은 다른 프로파일의 자격증명을 복사해 오지 않는다.

- **인증 필요**: 예

**Request:** `{ "user": "root", "tool": "codex", "name": "work" }` (`user`는 쿼리 파라미터로도 받는다 — 세 라우트가 같은 표기를 받게)

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `user` | string | 아니오 | 실행 계정 (생략 시 패널 계정). 프로파일은 계정별 — `alice`의 `work`와 `root`의 `work`는 다른 디렉터리다 |
| `tool` | string | 예 | `claude` 또는 `codex` |
| `name` | string | 예 | `^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`이고 `..`를 포함하지 않음. 이름이 곧 디렉터리 이름이므로 점으로 시작할 수 없고(`.`·`..`·숨은 디렉터리 불가), 구분자를 넣을 수 없다 |

**Response (200):** `{ "name": "work", "default": false, "path": "/root/.sfpanel-ai/codex/work", "logged_in": false }`

디렉터리는 `0700`으로 만들고, 패널이 root면 실행 계정에 넘긴다 — 자격증명을 쓰는 것은 그 계정이다. 검증 순서는 계정 → 도구 → 이름 → 경로이고, 이름은 검증한 뒤 이어붙이고 **이어붙인 경로**를 다시 기대 접두와 대조한다. 두 단계(`.sfpanel-ai`, `<도구>`)를 내려갈 때마다 그 단계가 실제 디렉터리인지 확인하고 심링크는 따라가지 않으며, 그 아래 작업은 모두 계정 홈의 디스크립터를 기준으로 수행한다 — 중간 단계를 갈아끼워 `mkdir`·소유권 변경·삭제를 홈 밖으로 유도할 수 없게. 각 단계의 권한(0700)과 소유자는 **이름이 아니라 그 디렉터리를 연 디스크립터**에 준다(`O_DIRECTORY`로 열고, 이름이 여전히 그 디렉터리 자체인지 — 심링크가 아닌지 — 확인한 뒤 `fchmod`·`fchown`): 홈 안에서는 하드 링크도 이름 기준 `chmod`·`chown`을 다른 파일로 돌릴 수 있고, 심링크를 따라가지 않는 호출로는 그것을 막지 못한다.

| 코드 | HTTP | 조건 |
|------|------|------|
| `INVALID_BODY` | 400 | 본문 파싱 실패, 또는 `name`이 위 형식에 맞지 않음 (메시지가 허용 형식을 알려준다) |
| `INVALID_ACCOUNT` | 400 | `user`가 허용 목록에 없음 |
| `INVALID_TOOL` | 400 | `claude`·`codex` 외 |
| `AI_PROFILE_EXISTS` | 409 | 같은 이름의 항목이 이미 있음 (디렉터리가 아닌 항목·심링크 포함) — 내용을 패널이 만들지 않은 디렉터리를 조용히 접수하지 않는다 |
| `INVALID_PATH` | 400 | `.sfpanel-ai` 또는 `<도구>` 단계가 심링크이거나 디렉터리가 아님 |
| `DIR_ERROR` | 500 | 디렉터리 생성 또는 소유권 지정 실패 (소유권 실패 시 방금 만든 빈 디렉터리는 되돌린다 — 쓸 수 없는 디렉터리가 남아 재시도를 `AI_PROFILE_EXISTS`로 막는 편이 더 나쁘다), 또는 `.sfpanel-ai`·`<도구>` 단계를 준비할 수 없음 |
| `INTERNAL_ERROR` | 500 | 프로파일 디렉터리 경로를 해석할 수 없음 (passwd의 홈이 절대경로가 아닌 경우) |

---

### DELETE /api/v1/ai/profiles/:tool/:name
프로파일 디렉터리를 지운다. 되돌릴 수 없다 — 그 계정을 그 도구에서 로그아웃시키고 그 프로파일의 설정을 함께 없앤다(UI의 확인 대화상자가 이 문장을 그대로 띄운다).

- **인증 필요**: 예
- **Path**: `tool` ∈ `claude` · `codex` · `name` — 프로파일 이름
- **Query**: `user` — 실행 계정 (생략 시 패널 계정)

**Response (200):** `{ "deleted": "work", "tool": "codex", "account": "root" }`

| 코드 | HTTP | 조건 |
|------|------|------|
| `INVALID_ACCOUNT` | 400 | `user`가 허용 목록에 없음 |
| `INVALID_TOOL` | 400 | `claude`·`codex` 외 |
| `INVALID_BODY` | 400 | `name`이 비어 있음 — 기본 프로파일은 도구 자신의 디렉터리이고 패널이 지울 것이 아니다 — 또는 `name`이 생성과 같은 형식 검사를 통과하지 못함 (메시지가 허용 형식을 알려준다) |
| `AI_PROFILE_IN_USE` | 409 | 그 (계정, 도구, 프로파일)로 살아있는 세션이 있음 (메시지에 개수) — 돌고 있는 CLI의 자격증명을 도중에 빼앗지 않는다 |
| `INVALID_PATH` | 400 | 그 이름의 디렉터리가 없음, 경로의 어느 단계나 말단이 심링크이거나 디렉터리가 아님, 또는 삭제 직전 재검사에서 이어붙인 경로가 프로파일 루트 밖으로 판정됨 |
| `INTERNAL_ERROR` | 500 | 세션 목록을 읽을 수 없어 사용 중인지 판단 못 함, 또는 프로파일 디렉터리 경로를 해석할 수 없음 (passwd의 홈이 절대경로가 아닌 경우) |
| `DIR_ERROR` | 500 | 프로파일 경로를 준비할 수 없음 (계정 홈을 열 수 없는 등) |
| `DELETE_ERROR` | 500 | 삭제 실패 |

말단은 `Stat`이 아니라 `Lstat`으로 본다 — 심링크는 따라가지 않고 거절한다 — 그리고 재귀 삭제에 넘기기 직전에 이름과 경로를 다시 대조한 뒤 검증된 디스크립터 기준으로 삭제한다. 두 호출 전에 한 검사를 근거로 `RemoveAll`하지 않는다.

---

### GET /api/v1/ai/dirs
새 세션 대화상자의 작업 디렉터리 제안.

- **Query**: `user`

**Response (200):** `{ "recent": ["/opt/stacks/app"], "stacks": ["/opt/stacks/app", "/opt/stacks/db"], "home": "/root" }`

---

### GET /api/v1/ai/sessions
세션 목록. 표(`ai_sessions`)와 tmux(`list-windows`)를 합쳐 생성순으로 반환.

**Response (200):**
```json
{
  "success": true,
  "data": [
    { "id": "3f9a1c2b7d4e", "tool": "claude", "title": "Claude · app", "run_as": "root", "cwd": "/opt/stacks/app", "profile": "work",
      "launch": { "continue": "last", "permission": "acceptEdits" },
      "state": "waiting", "reason": "permission", "since": "2026-09-14T01:12:40Z", "seen": false, "reports": true,
      "persistence": "service", "attached": false, "created_at": "2026-09-14T01:02:03Z" }
  ]
}
```

| 필드 | 설명 |
|------|------|
| `profile` | 그 세션이 쓰는 도구 설정 디렉터리(프로파일) 이름. 기본 프로파일이면 **필드 없음** — 탭 막대가 기본이 아닌 프로파일만 칩으로 보이고, 프로파일 삭제가 어떤 프로파일이 쓰이고 있는지 알기 위해 세션에 실려 있다 |
| `launch` | 그 세션을 시작할 때 고른 실행 옵션 (필드 구성은 아래 POST 참고). 아무것도 고르지 않았으면 **필드 없음** — 기능 이전에 만든 모든 행이 이미 그것이고, 저장 컬럼도 빈 문자열이다. argv 문자열이 아니라 고른 값이므로 UI가 그대로 말로 풀어 보여준다 |
| `state` | `working` · `waiting` · `shell`(도구 종료, 셸 프롬프트) · `ended`(tmux 세션 없음). 낱말은 예전 그대로 넷이라 옛 페이지도 이것만으로 동작한다. 어떻게 정하는지는 아래 |
| `reason` | 왜 그 상태인지. `waiting`과 함께: `permission`(승인을 기다림) · `question`(물어보고 기다림) · `error`(API 오류로 차례가 끝남, 또는 일하던 도구가 갑자기 꺼짐) · `done`(차례를 마침) · `attention`(벨만 울림 — Codex가 차례를 마쳤거나 승인을 기다리는데 어느 쪽인지는 모름) · `quiet`(조용하고 이유를 모름 — 짐작). `working`과 함께: `background`(차례는 마쳤고 뒤에서 도는 작업이나 예약이 남음). 그냥 `working`, `shell`, `ended`에는 **필드 없음**. `waiting`인데 이 필드가 없으면 옛 서버의 답이고, 그 `waiting`은 `quiet`와 같은 짐작이다 |
| `since` | 그 상태가 된 때. RFC 3339 UTC, 모르면 필드 없음 |
| `trailing` | `done`인데 뒤에서 셸이 아직 돌고 있는지(개발 서버를 띄워 둔 세션). 아니면 **필드 없음** |
| `seen` | 그 뒤로 누군가 이 세션을 보았는지(websocket-spec §7 보고 있음). `done`·`attention`·`error`는 보면 풀린 것이고 `permission`·`question`은 답할 때까지 남는다 — 그렇게 다루는 것은 페이지의 몫이고, 서버는 상태를 그대로 보낸다 |
| `reports` | 지금 창에서 도는 도구가 자기 상태를 알려 주는지. 훅이나 벨 설정을 받고 시작한 도구는 아직 아무 말이 없어도 `true`다. `false`면 상태는 짐작이다: 이 기능 전에 시작한 세션, 훅 없이 시작한 Claude Code(아래 POST), 창에서 손으로 시작한 것, `extra`로 `tui.notification…`을 바꾼 Codex, Gemini. 도구가 없는 세션도 `false`다: `shell`, `ended`, 그리고 도구가 꺼져서 `error`인 것 — `error`이면서 `reports`가 `false`면 창에는 셸만 남았고 `rerun`을 할 수 있다 |
| `would_report` | 지금 도구를 끝내고 다시 실행하면 상태를 알려 줄 세션인지: Claude Code 2.1.335 이상이고, `extra`에 `--settings`가 없고, 패널 실행 파일을 그 계정이 실행할 수 있음 — 또는 `extra`로 벨을 바꾸지 않은 Codex. `false`면 **필드 없음**이고, 도구가 돌고 있지 않은 세션에도 없다. "다시 실행하면 정확히 보여 줘요"는 `would_report`이면서 `reports`가 `false`인 세션에만 맞는 말이다. 버전은 도구 카드가 기억하는 것(10분)을 쓴다. 상태를 짐작하는 세션인데 버전을 모르면 뒤에서 한 번 알아보므로 다음 조회에 나타날 수 있다. 이미 `reports`인 세션 때문에 알아보지는 않는다 |
| `persistence` | `service`(계정의 tmux 서버가 `systemd-run`이 만든 transient 서비스 = PID 1 소유, 패널 재시작 생존) · `process`(setsid만, 패널 재시작 시 종료) |
| `unknown` | tmux 소켓에는 있으나 표에 없는 세션 (DB 유실, 그 세션보다 오래된 백업 복원). 목록은 패널 계정과 행이 가리키는 계정만이 아니라 소켓 디렉터리(`/run/sfpanel/ai/<uid>`)가 있는 허용 계정의 소켓을 모두 묻고, `run_as`는 그 세션을 찾은 소켓의 계정이다 — 접속(`/ws/ai/attach`)·텍스트·종료도 그 소켓에서 그 계정으로 한다 |
| `created_at` · `last_attached_at` · `ended_at` | RFC 3339 UTC (`2026-09-14T01:02:03Z`). 표의 컬럼이 `DATETIME`이라 드라이버가 이 형식으로 돌려준다 — 서버가 직접 만드는 값(생성 응답의 `created_at`, 방금 종료로 표시한 `ended_at`)도 같은 형식 |

**상태를 정하는 순서** (`deriveState`). 도구가 말한 것이 있으면 그것이고, 없을 때만 짐작한다.

1. 창의 명령이 셸이면 `shell`: 도구가 끝났거나, Ctrl+Z로 멈춰 두었다. 단 도구가 **일하다가 죽임을 당했으면** `waiting`/`error`다. 정상으로 끝난 도구는 `SessionEnd`가 표시를 지우므로, 적은 프로세스(`@sfpanel_pid`)가 없는데 표시가 `working`·`background`·`shells`·`permission`·`question`으로 남아 있으면 지우지 못하고 꺼진 것이다(메모리 부족). `since`는 셸이 마지막으로 무엇을 그린 때이고, 처음 알아차렸을 때 `error <epoch>`로 적어 둔다 — 적지 않으면 셸이 그릴 때마다 움직여 매번 새 일이 된다. 그 창에서 다른 것이 돌기 시작하면 표시를 지운다: 그것이 잘 끝난 뒤의 셸은 다시 `shell`이다.
2. Claude Code의 훅이 적은 상태(`@sfpanel_state`), **그것을 적은 도구가 지금 창의 터미널을 쥐고 있을 때만**(`@sfpanel_pid`). 죽임을 당한 도구는 표시를 지우지 못하고(`SessionEnd`가 불리지 않는다), Ctrl+Z로 멈춘 도구는 끝난 것이 아니라 지우지 않는데, 그 자리에서 손으로 시작한 다음 것은 훅이 없어 그것을 고쳐 적지 못한다. 그래서 적은 프로세스가 없어졌거나 앞에 나와 있지 않으면 표시는 없는 것으로 치고 3으로 간다. 멈춘 것을 다시 불러오면(`fg`) 다시 읽는다. 시간과 사람이 앞지른 것만 고친다: `working`인데 30초 동안 출력이 없으면 `quiet`(놓친 사건), `shells`가 30분이면 `done`과 `trailing`(`since`는 차례가 끝난 때 그대로), `permission`·`question`인데 그 뒤로 사람이 키를 쳤고(`@sfpanel_key`) **그리고** 그때부터 5초 넘게, 방금까지 출력이 이어지면 `working`. `background`는 스스로 끝나지 않는다: 밤새 도는 일과 멈춘 일을 여기서는 가릴 수 없다. 출력만으로 답했다고 보지 않는 이유: 하위 에이전트의 승인 창은 같은 창에서 다른 일이 계속 그려지는 동안 뜬다. 키만으로도 보지 않는 이유: 창 안에서 방향키를 누르면 화면이 한 번 다시 그려질 뿐이다. 보기만 한 것은 답이 아니다 — tmux의 `session_activity`는 접속하거나 마우스가 지나가기만 해도 움직이므로 쓰지 않는다.
3. 벨이 울렸고(`@sfpanel_bell`) 그 뒤로 사람이 키를 치지 않았으면 `attention`.
4. 나머지는 짐작: 5초 안에 출력이 있으면 `working`, 없으면 `quiet`.

표시는 표(`ai_sessions`)가 아니라 tmux 옵션에 있다. 목록이 어차피 하는 `list-windows` 한 번에 함께 읽히고, 행이 없는 세션에도 있으며, 패널이 재시작해도 남고 세션과 함께 사라진다.

| tmux 옵션 | 누가 적나 | 값 |
|------|------|------|
| `@sfpanel_state` (pane) | Claude Code 훅(`sfpanel session-event`) | `<상태> <epoch>`(밀리초까지, `1798162861.872`: 물은 지 1초 안에도 답한다. 훅의 때는 훅 프로세스가 시작한 때다) — `ready` `working` `background` `shells` `permission` `question` `error` `done`. 차례가 끝났을 때(`Stop`) 뒤에 셸(`shell`·`monitor`)만 남았으면 `shells`, 하위 에이전트·워크플로·모르는 것이나 예약이 하나라도 있으면 `background`다. 패널이 적는 때는 둘이다: 죽임을 당한 도구의 `error`, 그리고 `rerun`이 훅을 넘겨 다시 실행한 직후의 `started`(상태가 아니다 — 아직 아무 말이 없는 도구가 `reports`인 까닭) |
| `@sfpanel_asker` (pane) | 〃 | 누가 물었나: `main`(대화 자신), `agent`(하위 에이전트), 비어 있으면 말하지 않은 것. 대화가 물은 것은 대화가 다음으로 나아가면 답을 받은 것이고, 하위 에이전트가 물은 것은 대화의 차례가 끝나거나 다른 하위 에이전트가 보고해도 답할 때까지 남는다 |
| `@sfpanel_turn` (pane) | 〃 `UserPromptSubmit` | 일을 시작한 때. 앞 상태가 `working`이면 그대로 둔다. `background`·`shells`면 방금(10초 안에) 누가 세션을 만지지 않았을 때만 그대로 둔다 — 뒤에서 돌던 작업이 끝나 Claude Code가 스스로 잇는 차례는 같은 일의 계속이지만, 뒤에 개발 서버를 띄워 둔 채 친 프롬프트는 새 일이다(아니면 오후의 짧은 부탁이 아침부터 일한 것이 된다). 사건은 둘을 구분해 주지 않지만, 친 사람은 방금 Enter를 눌렀고 tmux의 `session_activity`가 그때를 안다 |
| `@sfpanel_pid` (pane) | 〃 | 위 둘을 적은 도구: `<pid> <시작한 때>`(부팅부터의 클록 틱, `/proc/<pid>/stat`). 번호는 다시 쓰이므로 둘이 함께여야 한 프로세스다. 훅은 터미널 없는 자기 세션에서 셸을 거쳐 돌므로, 위로 올라가며 처음 만나는 터미널의 작업(프로세스 그룹의 첫째)이 도구다. 같은 줄의 터미널 그룹으로 그것이 지금 앞에 나와 있는지도 안다. 찾지 못했으면 비고, 그때는 묻지 않고 읽는다 |
| `@sfpanel_bell` (pane) | tmux의 `alert-bell` 훅 | 마지막 벨의 epoch. `0`은 적히고는 있으나 아직 울리지 않은 창(`rerun` 직후) |
| `@sfpanel_seen` (session) | 패널 | 마지막으로 본 때의 epoch. 보기 시작할 때, 보기가 끝날 때, 보는 동안 새로 기다리게 되었을 때만 적는다 |
| `@sfpanel_key` (session) | 패널 | 사람이 키를 치거나 도구가 받는 클릭을 한 때의 epoch(websocket-spec §7 친 키). 도구가 무엇을 물은 뒤의 첫 키, 그리고 도구가 아무 말도 하지 않는 창에서는 벨 뒤의 첫 키와 Enter(10초에 한 번까지)만 적는다. tmux가 스스로 견주어(`if-shell -F`) 적을 것이 없으면 아무것도 적지 않는다 |

마지막 둘을 드물게 적는 이유: tmux는 어느 세션의 옵션이든 적을 때마다 그 계정에 붙은 **모든 화면**을 다시 그린다 — 화면마다 몇 KB이고, 화면 낭독기는 처음부터 다시 읽는다. 열려 있는 페이지에 대해서는 패널이 메모리에 기억한 것으로 답하고, tmux에는 훅이나 다시 시작한 패널이 알아야 하는 것만 남긴다.

**답하지 않은 물음은 하나다.** 상태가 `permission`·`question`이고 그 뒤로 사람이 키를 치지 않았으면, 뒤에 작업을 남긴 `Stop`과 새 승인 요청(`PermissionRequest`, `Notification`의 `permission_prompt`)은 상태도 시각도 바꾸지 않는다. 하위 에이전트들이 차례로 물을 때마다 새로 기다리는 것이 되지 않게 하기 위해서다. `permission_prompt`는 상태가 `question`이면 언제나 무시한다: `AskUserQuestion`에도 몇 초 뒤에 온다.

계정은 자기 tmux 서버의 주인이라 이 옵션에 무엇이든 쓸 수 있다. 그래서 아는 낱말과 정수만 받고, 미래의 시각은 지금으로 자른다. 프롬프트·답변·명령은 어디에도 적지 않는다.

---

### POST /api/v1/ai/sessions
세션 생성. 계정에 tmux 서버가 없으면 `systemd-run --unit=sfpanel-ai-<uid> --collect --uid=<계정> --gid=<gid> -p Type=forking -- tmux -f /dev/null -S /run/sfpanel/ai/<uid>/sfpanel …`(PID 1이 띄우는 transient 서비스), 이미 있으면 같은 소켓에 `new-session`만 보낸다. scope가 아니라 service인 이유: scope는 호출자(패널)를 fork하므로 패널의 마운트 네임스페이스(v0.78.11까지 설치된 유닛의 `PrivateTmp`)와 패널 환경변수를 그대로 물려받고, 패널을 재시작하면 살아남은 세션의 `/tmp`가 사라진다.

**Request:** `{ "tool": "claude", "cwd": "/opt/stacks/app", "run_as": "root", "title": "선택", "profile": "선택", "launch": { "continue": "last", "permission": "acceptEdits", "sandbox": "선택", "dangerous": false, "model": "선택", "extra": ["--flag"] } }`

**Response (200):** 생성된 세션 객체 (`state: "working"`).

`profile`은 그 (계정, 도구)의 `/ai/profiles` 목록에 있는 이름이어야 한다 — 선택기가 제시할 수 있었던 것만 받고, 없는 이름을 즉석에서 디렉터리로 만들지 않는다. 생략하거나 빈 문자열이면 기본 프로파일이고, 검증은 `cwd`보다 **먼저** 한다: 거절된 요청이 엉뚱한 자격증명으로 세션을 띄운 뒤여서는 안 된다. 기본이 아닌 프로파일은 세션을 만드는 그 명령에 `new-session -e <VAR>=<계정 홈>/.sfpanel-ai/<도구>/<이름>` 한 쌍으로 실린다(`VAR`은 Codex `CODEX_HOME`, Claude Code `CLAUDE_CONFIG_DIR`). 기본 프로파일은 쌍을 **아무것도** 붙이지 않는다.

프로세스 환경(`env -i …` 접두, `systemd-run --setenv=`)이 아니라 `-e`인 이유: tmux는 클라이언트의 환경을 세션에 복사하지 않고 `update-environment`가 지정한 것만 가져오며, 나머지는 tmux **서버**의 환경에서 온다. 접두에 실으면 그 계정의 *첫* 세션에만 닿고, 그 값이 서버의 전역 환경이 되어 이후 '기본'으로 만든 세션까지 조용히 같은 프로파일로 돌아간다 — 화면에 아무 표시도 없이 다른 계정에 타이핑하게 된다. `new-session -e`는 tmux 3.1a부터 있어 이 기능이 이미 요구하는 3.2 하한 아래다. 제목을 비우면 기본 제목은 도구와 디렉터리만 담는다: `Codex · myapp`. 프로파일은 탭의 칩이 보여준다 — 제목에 한 번 더 넣으면 18자쯤에서 잘리는 탭 폭을 깎고, 이름을 바꾸는 순간 그 사본만 낡는다(칩은 그대로 남는다).

`launch`는 **선택**이며, 생략하거나 빈 객체를 주면 도구를 옵션 없이 그대로 시작한다 — 저장 컬럼도 빈 문자열이라 기능 이전에 만든 행과 구분되지 않는다. 각 필드의 허용값은 **고른 도구가 자기 `--help`에 적어둔 것**이며(Claude Code 2.1.271 · Codex 0.154.0 기준), 다른 도구의 값은 번역하지 않고 거절한다 — Claude의 `acceptEdits`와 Codex의 `on-request`는 같은 개념의 두 표기가 아니다.

| `launch` 필드 | 타입 | `claude` | `codex` |
|------|------|------|------|
| `continue` | string | `last` → `--continue`(그 디렉터리의 마지막 대화) · `pick` → `--resume`(도구가 목록을 띄움) | `last` → `resume --last` · `pick` → `resume` — **플래그가 아니라 서브커맨드**라 argv 맨 앞에 온다 |
| `permission` | string | `--permission-mode`: `auto` · `manual` · `plan` · `acceptEdits` · `dontAsk` · `bypassPermissions` | `-a/--ask-for-approval`: `on-request` · `never` |
| `sandbox` | string | 없음 (주면 거절) | `-s/--sandbox`: `read-only` · `workspace-write` · `danger-full-access` |
| `dangerous` | bool | `--dangerously-skip-permissions` | `--dangerously-bypass-approvals-and-sandbox` |
| `model` | string | `--model <값>` | `-m <값>` |
| `extra` | string[] | 검증한 뒤 그대로 맨 뒤에 붙는다 | 같음 |

Codex는 고른 값과 별개로 **인라인**으로 띄운다: argv 맨 앞, 어떤 서브커맨드보다 앞에 `-c tui.alternate_screen=never`. 대화가 Codex의 대체 화면 안이 아니라 tmux 기록에 쌓여야 폰의 기록 보기(`GET /ai/sessions/:id/scrollback`)가 그것을 매끄럽게 스크롤할 수 있다 — 대체 화면의 Codex는 Codex만 스크롤할 수 있고, 폰에서는 휠 보고 하나·왕복 한 번에 한 행씩이었다. `--no-alt-screen` 플래그가 아니라 설정 덮어쓰기인 이유: 그 플래그는 Codex 0.81.0(openai/codex#8555)부터라 옛 Codex는 모르는 플래그에 바로 죽고, 0.81~0.148은 `resume` 뒤에 둔 그 플래그를 버린다. 설정 키는 옛 Codex가 모르는 키로 지나치고(0.80의 설정 구조체에 `deny_unknown_fields`가 없다), 루트의 `-c`는 `resume`에도 전달되므로 버전을 조사하지 않고 모든 버전에 붙인다. `extra`의 `-c tui.alternate_screen=always`는 그 뒤에 오므로 그것이 이긴다 — 데스크톱에서 대체 화면을 원하는 운영자의 길이다. `create`·`restart`·`rerun` 모두 같고, 이미 떠 있는 Codex는 다시 시작해야 인라인이 된다.

같은 자리에서 Codex의 **벨**도 켠다: `-c tui.notifications=true -c tui.notification_method=bel -c tui.notification_condition=always`. Codex는 차례가 끝날 때와 승인을 기다릴 때 벨을 울리고, 패널이 계정의 tmux 서버에 거는 `alert-bell` 훅(`set-option -pF @sfpanel_bell '#{window_activity}'`)이 그 시각을 적는다. tmux 자신의 `window_bell_flag`는 누가 붙어 있으면 켜지지 않아서, 이 훅이 없던 서버에서만 대신 쓴다. 훅은 그 서버의 모든 세션에 걸리므로 Claude Code가 울리는 자기 벨도 적히지만, 훅이 적은 상태가 있으면 벨은 보지 않는다.

Claude Code에는 `--settings <소켓 루트>/claude-hooks.json`(root 패널이면 `/run/sfpanel/ai/claude-hooks.json`, 0644, 비밀값 없음)을 고른 옵션 앞에 붙인다. 그 파일은 사건마다 `SFPANEL_PORT=0 '<패널 실행 파일>' session-event <사건> >/dev/null 2>&1 || :`를 동기 훅(제한 5초)으로 건다: `SessionStart`(startup·resume·clear·fork) · `UserPromptSubmit` · `Stop` · `StopFailure` · `Interrupt` · `PermissionRequest` · `Notification`(permission_prompt·elicitation_dialog·elicitation_url_dialog) · `PreToolUse`·`PostToolUse`(AskUserQuestion) · `SessionEnd`. `Notification`이 있는 이유: 샌드박스 명령의 네트워크 허락과 MCP 서버의 입력 창에는 `PermissionRequest`가 오지 않는다. 훅은 세션의 계정으로 돌면서 자기 pane의 옵션만 쓰고, 무엇이 잘못돼도 출력 없이 0으로 끝난다. JSON을 명령줄에 넘기지 않는 이유는 `rerun`이 명령을 셸에 타자로 치기 때문이고, `SFPANEL_PORT=0`은 이 하위 명령을 모르는 옛 실행 파일로 되돌렸을 때 그것이 낱말을 설정 경로로 알고 패널을 띄우지 못하게 한다. 파일은 쓰기 직전마다 있는지·맞는지 확인하고, 다르면 이름 바꾸기로 갈아 끼운다.

다음이면 훅 없이 시작하고(세션은 그대로 뜨고 상태는 짐작한다 — `reports: false`) 이유를 로그에 남긴다: Claude Code가 2.1.335보다 오래됐거나 버전을 모름 — 모르는 사건이 하나라도 있으면 Claude Code가 시작할 때 경고 창을 띄우고 키를 기다리고, 그 전에는 `Interrupt`가 없어 Esc로 거절한 승인이 기다리는 채로 남는다 · `extra`에 `--settings`나 `--settings=…`가 있음 · 패널 실행 파일이나 그 위의 어느 디렉터리를 그 계정이 실행할 수 없음 · 파일을 쓸 수 없음. 버전은 도구 카드와 같은 조사(로그인 셸, 10분 캐시)로 알고, 세션을 시작하면서 네트워크에 묻지 않는다.

`model`은 `^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`, `extra`는 최대 8개·각 64자·`^-{0,2}[A-Za-z0-9][A-Za-z0-9=._,:/@-]*$`이다. 문자 집합에 공백이 없으므로 따옴표가 필요한 값은 애초에 표현할 수 없다. 거절 메시지는 어긋난 규칙(`model`·`argument` …)을 지목하되 짧다 — 대화상자가 같은 규칙을 먼저 검사해 필드 옆에 그 언어의 문장을 띄우므로, 서버 문장은 로그 줄이자 최후의 대체 텍스트다. 옵션은 `bash -lic '<~/.local/bin을 PATH 맨 앞에>; … command "$0" "$@"; … exec bash -l' <도구> <인자…>`의 `"$@"`로 **한 원소당 한 단어씩** 전달되어 셸이 다시 파싱하지 않는다 — 이것이 `extra`를 받을 수 있는 근거이므로, 래퍼를 하나의 문자열로 "단순화"하면 안 된다. 행에는 argv가 아니라 **고른 값**이 JSON으로 남는다(마이그레이션 38).

도구가 끝나면 그 자리에 로그인 셸이 남는다(`shell`). **Ctrl+Z로 멈춘 도구는 끝나지 않는다**: 래퍼가 그 곁에 운영자의 셸을 하나 띄우고, 거기서 `fg`를 치거나 그 셸을 나가면 도구가 같은 프로세스로 돌아온다. 셸에 자기 작업이 있으면 `fg`는 그것을 먼저 부른다. 래퍼가 곧바로 `exec bash -l`을 하던 때에는 bash가 그 전에 멈춘 작업을 끝내 버려서, Claude Code가 안내하는 `fg`가 "no such job"이었다. 함수를 물려주는 것은 bash만 할 수 있어, `/bin/bash`가 없는 서버의 `sh` 래퍼는 예전 그대로다. 도구가 터미널을 잡기 전에 누른 Ctrl+C도 세션을 닫지 않고 셸을 남긴다.

검증은 도구 → 계정 → 프로파일 → **실행 옵션** → `cwd` 순서다: 거절된 옵션 집합이 이미 세션을 띄운 뒤여서는 안 된다.

| 코드 | HTTP | 조건 |
|------|------|------|
| `INVALID_TOOL` | 400 | `claude`·`codex`·`gemini`·`shell` 외 |
| `INVALID_ACCOUNT` | 400 | `run_as`가 허용 목록에 없음 |
| `INVALID_BODY` | 400 | `profile`이 그 계정·도구의 목록에 없음, 또는 프로파일이 없는 도구(`gemini`·`shell`)에 이름을 줌 (메시지가 `profile:`로 시작); `launch`의 어느 값이든 위 허용값·형식을 벗어남, 또는 실행 옵션이 없는 도구(`gemini`·`shell`)에 옵션을 줌 (메시지가 `launch:`로 시작하고 어긋난 규칙을 지목한다) |
| `AI_LAUNCH_ROOT_DANGER` | 400 | `launch.dangerous`이고 도구가 `claude`이며 실행 계정이 uid 0 — CLI 자신이 `--dangerously-skip-permissions cannot be used with root/sudo privileges`로 거부하는 조합이라 spawn 전에 거절한다 (메시지가 그 계정 이름을 든다). Codex의 우회 플래그에는 그런 규칙이 없어 root로도 허용한다 — 이 비대칭은 두 CLI의 것이다. **생성 시점에만** 검사한다: `rerun`·`restart`는 다시 검사하지 않는다(아래) |
| `INVALID_PATH` | 400 | `cwd`가 상대경로 / 없음 / 디렉터리 아님 (메시지에 사유) |
| `TMUX_MISSING` | 503 | tmux 미설치, 또는 3.2 미만 (메시지에 요구 버전과 발견 버전) |
| `AI_SESSION_LIMIT` | 409 | 살아있는 세션 20개 |
| `COMMAND_FAILED` | 500 | tmux/systemd-run 실패 |

---

### PATCH /api/v1/ai/sessions/:id
`{ "title": "새 이름" }` — 표에만 반영(최대 64자). `INVALID_BODY`(400, 빈 제목) · `AI_SESSION_NOT_FOUND`(404).

### POST /api/v1/ai/sessions/:id/rerun
`shell` 상태의 창에 도구 이름 + 그 행의 실행 옵션 argv를 다시 입력한다(`send-keys` 한 인자 — tmux는 인접 인자 사이에 아무것도 넣지 않으므로 나누면 `claude--continue`가 타이핑된다). 여기서는 옵션이 그 pane의 셸을 한 번 거치는데, 이것이 `extra` 토큰에서 공백과 셸 메타문자를 금지하는 이유다. 패널이 붙이는 말(Claude Code의 `--settings <파일>`, Codex의 `-c …`)도 함께 친다 — 이 기능 전에 시작한 세션은 이렇게 도구를 다시 실행하면 상태를 알려 주기 시작한다. 치기 전에 tmux 호출 한 번으로 앞 실행이 남긴 표시를 모두 지우고 벨 훅을 건다: 옵션은 그것을 적은 프로그램보다 오래 남고, 옛 패널이 띄운 tmux 서버에는 훅이 없다. 창이 셸인지는 **치기 직전에** 본다: 도구의 버전을 알아내느라 그 계정의 로그인 셸을 몇 초 기다릴 수 있고, 그 사이 손으로 띄운 도구에 치면 명령 줄이 프롬프트가 된다. 보는 것은 상태가 아니라 창이다: 도구가 꺼져 `error`인 세션도 창은 셸이고, 다시 실행하는 것이 그 세션에 할 일이다. 같은 세션을 다시 시작하거나 지우는 요청은 한 번에 하나다 — 기다리는 동안 화면에 보이는 것이 없어 한 번 더 누르게 된다. 친 뒤 3초까지도 하나로 친다: 셸이 도구를 띄우기 전에는 창이 아직 셸로 보인다. `AI_SESSION_NOT_FOUND`(404, 없는 id) · `AI_SESSION_STATE`(409, 창이 셸이 아니거나, 셸 세션이거나, 이미 다시 시작하거나 지우는 중) · `COMMAND_FAILED`(500, `send-keys` 자체가 실패) · `INTERNAL_ERROR`(500, 저장된 실행 옵션을 읽을 수 없거나 이 패널이 만들 수 없는 값 — 더 새로운 패널이 쓴 행). 생성 시점의 root 규칙(`AI_LAUNCH_ROOT_DANGER`)은 다시 적용하지 않는다 — `restart` 항목에 이유를 적었다.

### POST /api/v1/ai/sessions/:id/restart
`ended` 세션을 같은 도구·디렉터리·계정·프로파일·실행 옵션으로 다시 만든다 — 만들 때의 로그인으로, 만들 때 고른 방식으로 돌아온다. `AI_SESSION_NOT_FOUND`(404, 없는 id) · `AI_SESSION_STATE`(409, 아직 살아있거나, 이미 다시 시작하거나 지우는 중) · `INVALID_PATH`(400, 디렉터리가 사라짐) · `TMUX_MISSING`(503, 미설치 또는 3.2 미만) · `AI_SESSION_LIMIT`(409, 살아있는 세션 20개 — 다시 시작도 생성과 똑같이 살아있는 세션을 하나 늘리므로 같은 상한을 지킨다. 그러지 않으면 끝난 탭 20개가 공짜 세션 20개다) · `COMMAND_FAILED`(500, 다시 만드는 명령 자체가 실패) · `INTERNAL_ERROR`(500, 저장된 실행 옵션을 읽을 수 없거나 이 패널이 만들 수 없는 값 — `rerun`과 같은 답이다. 이 경우엔 아무 명령도 실행되지 않았으므로 `COMMAND_FAILED`와 구분한다).

생성 시점의 root 규칙(`AI_LAUNCH_ROOT_DANGER`)은 **다시 적용하지 않는다**. `claude` + `dangerous` 행은 root가 아닌 계정으로 만들어졌으므로, 여기서 root라면 행 아래에서 계정이 바뀐 것이다. 다시 시작에는 계정 선택기가 없어 거절하면 삭제밖에 남지 않는 탭이 되고, 패널이 인용하려던 그 문장(Claude 자신의 거부)은 pane에 그대로 찍혀 운영자가 읽고 조치할 수 있다. `rerun`도 같은 이유로 같다.

### DELETE /api/v1/ai/sessions/:id
살아있으면 `kill-session`, 행 삭제, 그 세션의 업로드 디렉터리(`POST /ai/sessions/:id/upload`) 삭제. `AI_SESSION_NOT_FOUND`(404) · `AI_SESSION_STATE`(409, 다시 시작하는 중이거나 — `rerun`이 친 뒤 3초까지 — 이미 지우는 중). 다시 시작하는 도중에 지우면 끝난 세션으로 보고 행만 지운 뒤, 곧 뜬 세션이 행 없이 남았다. **Response:** `{ "deleted": "<id>" }`

### GET /api/v1/ai/sessions/:id/scrollback
폰의 "기록 보기"가 스크롤하는 사본. tmux는 브라우저 터미널의 대체 화면에 그려 브라우저에는 한 화면만 있으므로, tmux를 통해 기록을 스크롤하면 한 줄마다 왕복이 필요했다 — 페이지는 이 사본을 받아 픽셀 단위로 직접 스크롤한다. 먼저 `display-message -p '#{alternate_on} #{pane_in_mode} #{pane_width} #{pane_height}'`로 pane의 상태와 크기를 읽는다. 대체 화면이거나(`alternate`) 복사 모드면(`copy_mode`) 사본 없이(`text: ""`) 그 상태만 돌려준다: 대체 화면의 프로그램(vim·대체 화면으로 띄운 Codex 등)은 기록을 자기 안에 갖고 있고 capture-pane은 그 프로그램이 시작하기 전 셸의 화면을 돌려주며, 복사 모드의 pane은 기록의 어느 지점을 보여주고 있어 사본의 맨 아래가 보이는 화면이 아니다. 페이지는 이때, 그리고 `cols`·`rows`가 자기 크기와 다를 때(크기를 바꾸는 중) tmux로 줄 단위 스크롤한다. 아니면 `capture-pane -p -e -J -S -2000` — `-e` 색, `-J` 이어 붙인 줄(첨부 시 replay와 같음), 화면 마지막 행까지 **빈 행 포함**, 마지막 개행만 뺀다: 사본의 맨 아래가 페이지가 보여주는 화면과 행 단위로 같아야 기록 보기가 보던 화면에서 바로 열린다. `AI_SESSION_NOT_FOUND`(404, 잘못된 id이거나 끝난 세션) · `INVALID_ACCOUNT`(400, 세션 계정이 사라짐). **Response:** `{ "alternate": false, "copy_mode": false, "cols": 47, "rows": 44, "text": "..." }`

### POST /api/v1/ai/sessions/:id/upload
세션에 파일 하나를 첨부한다 — 스크린샷이나 로그를 AI CLI에 보여 주려고. `multipart/form-data`, 필드 `file`, 파일당 **25 MiB**. 세션이 도는 노드의, 세션 실행 계정 홈 아래 `<홈>/.sfpanel-ai/uploads/<세션 id>/`에 저장하고 그 **절대 경로**를 돌려준다. 페이지는 그 경로를 프롬프트(작성창의 초안, 또는 터미널)에 넣는다. `/tmp`가 아닌 이유: 패널 유닛이 `PrivateTmp`면 세션과 다른 `/tmp`를 본다.

- 디렉터리는 0700·파일은 0600이고, 패널이 root면 세션 계정 소유로 넘긴다. 홈은 그 계정이 마음대로 바꿀 수 있는 곳이라 `.sfpanel-ai` → `uploads` → `<id>`를 프로파일 디렉터리와 같은 방식(`os.Root`, 단계마다 `lstat`, 권한·소유자는 디스크립터로)으로 내려간다: 어느 단계든 심볼릭 링크면 `INVALID_PATH`. 파일의 소유자도 닫기 전에 **쓴 그 디스크립터**에 준다 — 이름으로 주면, 그 디렉터리의 주인인 계정이 쓰는 사이 파일을 옮기고 같은 이름에 다른 파일의 하드 링크를 둘 수 있다.
- 저장 이름은 `<UTC 시각 YYYYMMDD-HHMMSS>-<정리한 이름>`. 정리: 기본 이름만, 글자·숫자·`.`·`_`·`-` 밖은 `-`, 앞의 점 제거, 80자·200바이트까지(확장자 유지 — 한글은 글자당 3바이트이고 파일 시스템의 이름 한도는 255바이트다). 프롬프트와 셸 명령에 따옴표 없이 들어갈 수 있어야 하기 때문이다. 같은 이름이 있으면 `-2`, `-3`…을 붙이고 **덮어쓰지 않는다**.
- 세션을 삭제하면(`DELETE /ai/sessions/:id`) 그 세션의 업로드 디렉터리도 지운다.
- 클러스터: `?node=`가 있으면 프록시가 gRPC(4MB 한도)가 아니라 HTTP 중계로 넘긴다.

**Response:** `{ "path": "/home/alice/.sfpanel-ai/uploads/3f9c2a1b7d40/20261114-093005-Screen-Shot.png", "name": "20261114-093005-Screen-Shot.png", "size": 48213 }`

| 코드 | HTTP | 조건 |
|------|------|------|
| `AI_SESSION_NOT_FOUND` | 404 | 그런 세션이 없음(행도 없고 살아 있지도 않음) |
| `INVALID_REQUEST` | 400 | `file` 필드가 없음 |
| `FILE_TOO_LARGE` | 413 | 25 MiB 초과. 아무것도 남기지 않는다 |
| `INVALID_PATH` | 400 | 업로드 디렉터리로 가는 길에 심볼릭 링크나 파일이 있음 |
| `INVALID_ACCOUNT` | 400 | 세션의 실행 계정이 더는 없음 |

### GET /api/v1/ai/prefs
터미널 페이지의 개인 설정: 다시 보낼 글(**스니펫**)과 터미널 아래 **키 줄의 구성**. 브라우저가 아니라 패널에 두어 폰과 데스크톱이 같은 것을 본다. `terminal_prefs` 표(db-schema ID 41)에 노드별로 저장하고 복제하지 않는다 — 페이지는 `?node=` 없이 **접속한 노드**에 묻는다(보고 있는 노드를 바꿔도 내 스니펫은 그대로).

**Response:**
```json
{
  "snippets": [ { "kind": "agent", "body": "테스트를 돌리고 실패한 것만 고쳐줘" }, { "kind": "shell", "body": "docker compose logs -f --tail 100" } ],
  "keysets": { "agent": [ [ { "id": "esc" }, { "id": "ctrl-b" }, { "label": "/compact", "text": "/compact", "enter": true } ] ] }
}
```
저장된 것이 없으면 `{"snippets": [], "keysets": {}}`. `keysets`에 없는 종류는 패널의 기본 키를 쓴다. 읽을 수 없거나 아래 검증을 통과하지 못하는 행은 빈 값으로 응답한다.

### PUT /api/v1/ai/prefs/snippets
**Request:** `{ "snippets": [ { "kind": "agent" | "shell", "body": "…" }, … ] }` — 목록 **전체**를 보이는 순서대로. 마지막 저장이 이긴다. **Response:** `{ "snippets": [...] }`. 본문 1 MiB 초과는 413.

한도와 검증(어기면 `INVALID_REQUEST` 400, 메시지가 이유를 말한다): 100개까지, 각 2000자까지, 빈 글 불가, 줄바꿈·탭 외의 제어 문자 불가, 같은 종류의 같은 글 중복 불가.

### PUT /api/v1/ai/prefs/keysets
**Request:** `{ "keysets": { "agent": [[키…], …], "shell": [[키…], …] } }` — 모든 종류를 한 번에. 빠진 종류, 또는 쪽이 0개인 종류는 기본 키로 돌아간다. **Response:** `{ "keysets": {...} }`. 본문 1 MiB 초과는 413.

키는 둘 중 하나다: 페이지가 아는 키 `{ "id": "esc" }`(`^[a-zA-Z0-9-]{1,24}$` — 패널은 형태만 보고, 어떤 id가 있는지는 페이지의 `lib/terminalKeysets.ts`가 안다. 모르는 id는 페이지가 빼고 그린다), 또는 운영자가 만든 키 `{ "label": "≤8자", "text": "≤64자", "enter": true|false }`(`text`를 입력하고 `enter`면 Enter까지). 한도: 종류는 `agent`·`shell`, 종류별 6쪽, 쪽마다 1~7키, `label`·`text`에 제어 문자(줄바꿈 포함) 불가. 어기면 `INVALID_REQUEST` 400.

### GET /api/v1/ai/sessions/:id/text
세션의 기록과 현재 화면을 평문으로 돌려준다 — 터미널 페이지의 "텍스트 선택" 창이 쓴다. tmux는 브라우저 터미널의 대체 화면에 그리므로 브라우저에는 한 화면만 있고 나머지 기록은 tmux에 있다. `capture-pane -p -J -S -2000`: `-J`가 pane 폭에서 줄바꿈된 줄을 이어 붙여 복사한 명령·경로가 끊기지 않는다. 줄 끝 공백과 마지막 출력 아래 빈 줄은 뺀다. `AI_SESSION_NOT_FOUND`(404, 잘못된 id이거나 끝난 세션) · `INVALID_ACCOUNT`(400, 세션 계정이 사라짐). **Response:** `{ "text": "..." }`

---

## Docker 이미지 — 업데이트 확인 API

### GET /api/v1/docker/images/updates
실행 중인 컨테이너에서 사용하는 이미지의 업데이트 가능 여부 확인. Docker Hub의 최신 다이제스트와 로컬 다이제스트를 비교합니다.

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`

**Response (200):**
```json
{
  "success": true,
  "data": [
    {
      "image": "nginx:latest",
      "current_digest": "sha256:abc123...",
      "latest_digest": "sha256:def456...",
      "update_available": true
    }
  ]
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `image` | string | 이미지 이름:태그 |
| `current_digest` | string | 현재 로컬 이미지 다이제스트 |
| `latest_digest` | string | 레지스트리 최신 다이제스트 |
| `update_available` | boolean | 업데이트 가능 여부 |

---

## Docker 네트워크 — 상세 조회 API

### GET /api/v1/docker/networks/:id/inspect
Docker 네트워크 상세 정보 조회. 연결된 컨테이너 목록, 서브넷, 게이트웨이 정보 포함.

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 네트워크 ID 또는 이름 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "id": "abc123def456...",
    "name": "my-network",
    "driver": "bridge",
    "scope": "local",
    "internal": false,
    "subnet": "172.18.0.0/16",
    "gateway": "172.18.0.1",
    "containers": [
      {
        "id": "abc123def456",
        "name": "my-container",
        "ipv4_address": "172.18.0.2/16",
        "ipv6_address": "",
        "mac_address": "02:42:ac:12:00:02"
      }
    ],
    "created": "2026-03-15T10:00:00Z"
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `id` | string | 네트워크 ID |
| `name` | string | 네트워크 이름 |
| `driver` | string | 네트워크 드라이버 (bridge, overlay 등) |
| `scope` | string | 범위 (local, swarm) |
| `internal` | boolean | 내부 네트워크 여부 |
| `subnet` | string | 서브넷 CIDR |
| `gateway` | string | 게이트웨이 IP |
| `containers` | array | 연결된 컨테이너 목록 |
| `created` | string | 생성 일시 (ISO 8601) |

---

## Docker Compose — 추가 API

### POST /api/v1/docker/compose/:project/up-stream
Compose 프로젝트 시작 (SSE 스트리밍). 배포 진행 상황을 실시간으로 전달합니다.

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`
- **응답 형식**: `text/event-stream` (표준 JSON 응답이 아님)
- **배포 직전 재검사**: `/up`과 같은 검사가 적용되며, 거부되면 `phase`가 `"error"`인 이벤트로 해당 경로가 전달됩니다.

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Response:** SSE 스트림 (각 이벤트는 JSON)
```
data: {"phase":"deploy","line":"Starting deployment..."}

data: {"phase":"deploy","line":"Creating network my-project_default"}

data: {"phase":"complete","line":"Deployment completed successfully"}
```

에러 발생 시 `phase`가 `"error"`인 이벤트가 전송됩니다.

---

### POST /api/v1/docker/compose/:project/validate
Compose 설정 파일 검증 (`docker compose config`).

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "valid": true,
    "message": "Configuration is valid"
  }
}
```

검증 실패 시:
```json
{
  "success": true,
  "data": {
    "valid": false,
    "message": "services.web.image must be a string"
  }
}
```

---

### POST /api/v1/docker/compose/:project/check-updates
Compose 프로젝트의 서비스 이미지 업데이트 가능 여부 확인.

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Request Body:** 없음 (빈 POST)

**Response (200):** `{ project, images: [{ image, tag, current_id, current_digest, remote_digest, has_update, pulled, error }], has_updates }`. `image`는 컨테이너를 만들 때 쓴 이름입니다(이미지를 받기만 하고 올리지 않으면 Docker는 그 컨테이너를 `sha256:…`로 부릅니다). `pulled: true`는 컨테이너가 쓰는 것보다 새 이미지가 이 서버에 이미 있다는 뜻이며, 그때는 레지스트리에 닿지 않아도 `has_update`가 참입니다. 이름 없이 이미지 ID로 만든 컨테이너는 빠집니다.

---

### POST /api/v1/docker/compose/:project/update
Compose 스택 업데이트 (이미지 풀 + 컨테이너 재생성). 업데이트 전에 컨테이너가 **실제로 쓰고 있는** 이미지를 저장하여 롤백을 지원합니다(태그가 가리키는 이미지가 아님).

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`
- **배포 직전 재검사**: 재생성 단계에서 `/up`과 같은 검사가 적용됩니다. 해석된 설정이 패널 자체 경로를 바인드하면 `COMPOSE_ERROR` (500)로 거부되고 이미지 풀만 끝난 상태로 남습니다.

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "output": "Pulling images... Recreating containers..."
  }
}
```

---

### POST /api/v1/docker/compose/:project/update-stream
Compose 스택 업데이트 (SSE 스트리밍). 풀 및 재생성 진행 상황을 실시간으로 전달합니다.

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`
- **응답 형식**: `text/event-stream` (표준 JSON 응답이 아님)
- **배포 직전 재검사**: 재생성 단계에서 `/up`과 같은 검사가 적용되며, 거부되면 `phase`가 `"error"`인 이벤트로 전달됩니다.

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Response:** SSE 스트림 (각 이벤트는 JSON)
```
data: {"phase":"pull","line":"Starting update..."}

data: {"phase":"update","line":"Pulling nginx:latest..."}

data: {"phase":"complete","line":"Update completed successfully"}
```

---

### POST /api/v1/docker/compose/:project/rollback
이전 이미지 버전으로 롤백. `update` 또는 `update-stream` 실행 시 저장된 이전 이미지 정보를 사용합니다.

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "output": "Rolling back images... Recreating containers..."
  }
}
```

---

### GET /api/v1/docker/compose/:project/has-rollback
프로젝트에 롤백 데이터가 존재하는지 확인.

- **인증 필요**: 예
- **Docker**: 소켓이 없으면 `503 DOCKER_UNAVAILABLE`

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 프로젝트 이름 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "has_rollback": true
  }
}
```

---

### POST /api/v1/docker/compose/:project/migrate/preflight
스택을 다른 노드로 이관하기 전 사전 점검(dry-run). 실제 이관은 하지 않고 차단 사유(`blocks`)와 경고(`warnings`)만 반환합니다. 클러스터가 활성화되어 있어야 합니다 (v0.43.0+). 스택이 있는 노드를 `?node=`로 지정합니다. 매니저의 스택은 그 매니저가 점검하고, 에이전트의 스택은 요청을 받은 매니저가 점검합니다 — 원본 쪽 사실은 에이전트의 `GET …/migrate-source/info`에서 받습니다(아래 `migrate` 참조).

- **인증 필요**: 예
- **매니저 전용** — 에이전트에는 이 라우트가 없습니다
- **Docker**: Docker에 연결할 수 없는 노드(소켓이 없음)는 `503 DOCKER_UNAVAILABLE`. 에이전트의 스택을 점검하는 매니저는 자기 Docker를 쓰지 않으므로 예외입니다

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 소스 스택(프로젝트) 이름 |

**Request Body:**
```json
{
  "targetNodeId": "node-b",
  "overwriteAcked": false
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `targetNodeId` | string | 예 | 이관 대상 노드 ID |
| `overwriteAcked` | boolean | 아니오 | 대상에 동일 id 스택이 존재할 때 덮어쓰기를 명시적으로 승인 (기본 `false`) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "blocks": [
      { "code": "arch-mismatch", "message": "source (arm64) and target (amd64) architectures differ" }
    ],
    "warnings": [
      { "code": "system-bind", "message": "stack uses host/system bind mounts (e.g. docker.sock); these are not copied and must exist on the target" }
    ]
  }
}
```

**차단 코드 (`blocks` — 이관 거부):**
| 코드 | 조건 |
|------|------|
| `same-node` | 소스와 대상이 같은 노드 |
| `arch-mismatch` | 소스/대상 CPU 아키텍처 불일치 |
| `insufficient-disk` | 대상 여유 공간이 추정 이관 크기보다 작음 (스택 루트와 Docker 저장소가 같은 파일시스템이면 합계로, 다르면 스택 파일·바인드 데이터를 스택 루트 쪽으로) |
| `insufficient-disk-docker` | 대상 Docker 저장소의 여유 공간이 볼륨·이미지 데이터보다 작음 (스택 루트와 다른 파일시스템일 때) |
| `port-conflict` | 대상이 스택의 호스트 포트를 이미 사용 중. 사전 점검은 disposition을 받지 않으므로 `clone`이어도 차단입니다 |
| `stack-exists` | 대상에 동일 id 스택이 이미 존재 (`overwriteAcked`로 승인 필요) |
| `source-version` | 원본 에이전트가 원본 세션이 없는 이전 릴리스(`migrate-source/info`가 404이거나 `session_version`이 없음) — 에이전트를 올려야 합니다. 원본의 사실을 받지 못했으므로 이 차단 하나만 옵니다 |
| `target-version` | 원본이 에이전트인데 대상이 이관 정책을 모르는 이전 릴리스(`target-info`에 `import_policy`가 없음) — 그런 대상은 에이전트의 번들을 번들의 말대로, 매니저의 규칙으로 받으므로 보내지 않습니다. 대상을 올려야 합니다 |
| `compose-forbidden` | 스택이 금지 계층(`/etc/sfpanel`·`/var/lib/sfpanel`·`/root/.ssh`·`/etc/sudoers.d` 바인드 — 패널 자신의 비밀)을 요청함. 메시지에 항목을 `, `로 나열합니다(`the stack binds the panel's own secrets, which no target takes: …`). 이 계층은 `acknowledgedRisks`로도 풀리지 않아 대상이 원본을 멈춘 뒤 `COMPOSE_FORBIDDEN`으로 거부하므로, 원본을 멈추기 전에 막습니다. 원본이 매니저면 그 매니저가 compose 파일과 resolved 문서를 직접 읽어 판단합니다. 원본이 에이전트면 에이전트가 보낸 목록(`migrate-source/info`의 `forbidden_findings`)이며, 빠뜨려도 지금처럼 대상이 거부합니다. `forbidden_findings`를 보내지 않는 이전 릴리스의 에이전트가 원본이면 이 차단은 오지 않습니다 |

**경고 코드 (`warnings` — 승인 후 진행 가능):**
| 코드 | 조건 |
|------|------|
| `system-bind` | 호스트/시스템 바인드 마운트(예: docker.sock, /dev)는 복사되지 않으며 대상에 존재해야 함 |
| `external-volume` | external 볼륨의 데이터도 복사됨 — 다른 스택과 공유하는 데이터가 중복될 수 있음 |
| `absolute-bind-write` | 절대 경로 바인드의 데이터가 대상의 같은 절대 경로에 쓰임(보호된 시스템 경로는 건너뜀). 원본이 에이전트이면 대상이 이런 스택을 거부합니다(`migrate-import` 참조) |
| `compose-risky` | 원본이 에이전트이고 스택이 위험 계층(docker.sock 같은 민감한 호스트 경로 바인드, `privileged`, 호스트 네임스페이스, 위험한 capability·그룹·보안 옵션, 디바이스)을 요청함. 메시지에 항목을 `, `로 나열합니다(`the stack asks for host access that runs on the target as it is: …`). `migrate`의 `acknowledgedRisks`에 없는 항목이 있으면 대상이 원본을 멈춘 뒤 `COMPOSE_RISKY`로 거부하므로, 화면은 이 경고의 항목을 보여 주고 승인받은 그 문장들을 보냅니다. 에이전트가 보낸 목록(`migrate-source/info`의 `risky_findings`)이라 막는 근거가 아니며, 거부는 지금처럼 대상이 번들의 compose를 직접 읽어 합니다 — 에이전트가 목록에서 뺀 항목은 승인되지 않은 것이라 대상이 그 항목을 이름 대어 거부합니다. `risky_findings`를 보내지 않는 이전 릴리스의 에이전트가 원본이면 이 경고는 오지 않습니다 |
| `large-transfer` | 추정 이관 크기가 5 GiB를 넘음 — 오래 걸릴 수 있음 |
| `device-required` | 디바이스/GPU 요청 — 대상에 동등 하드웨어 필요 |
| `target-unreachable` | 대상 노드 조회 실패 — 디스크/포트/아키텍처/덮어쓰기 점검이 생략됨. 보고서에는 경고로 오지만 `migrate`는 원본을 멈추기 전에 이 경우를 거부합니다 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_NAME` | 400 | 유효하지 않은 프로젝트 id |
| `INVALID_BODY` | 400 | 잘못된 요청 본문 |
| `MISSING_FIELDS` | 400 | targetNodeId 누락 |
| `INTERNAL_ERROR` | 400 | 클러스터 미활성 |
| `COMPOSE_ERROR` | 400 | compose 설정 해석 실패. 에이전트의 스택이면 원본에 묻지 못함(`could not query the source node`), 원본이 404가 아닌 오류로 답함(`the source could not report its stack: …` — Docker가 없는 에이전트의 503 등), 원본의 답을 읽지 못함 |

---

### POST /api/v1/docker/compose/:project/migrate
스택을 `targetNodeId` 노드로 **콜드 이관**(SSE 스트리밍). 소스를 정지시켜 일관된 스냅샷을 만든 뒤 번들로 패키징해 대상에 전송하고, 대상이 정상(healthy)으로 확인되면 disposition을 적용합니다. finalize 이전 단계에서 실패하면 소스는 다시 실행 상태로 복구됩니다. 클러스터가 활성화되어 있어야 합니다 (v0.43.0+). 스택이 있는 노드를 `?node=`로 지정합니다.

- **매니저의 스택**: 그 매니저가 직접 실행하고 번들을 대상에 보냅니다.
- **에이전트의 스택**: 요청을 받은 매니저가 실행합니다(중개). 에이전트의 원본 세션(`POST …/migrate-source`)을 열어 에이전트가 스택을 멈추고 번들을 만들게 하고, 번들을 디스크에 쓰지 않고 받는 대로 대상의 `migrate-import`로 흘려보낸 뒤, 대상이 어떻게 받았는지(`imported`·`failed`·`unknown`)를 원본에 알립니다. 원본은 그 말에 따라 disposition을 적용하거나 스택을 다시 켜거나 멈춘 채로 둡니다. 이 매니저는 자기 Docker를 쓰지 않습니다. 실패 지점별로 원본이 어떻게 되는지는 `docs/specs/cluster-ops.md`의 "Stack migrations"를 보세요.

진행은 요청과 분리되어 있어 브라우저가 떠나도 끝까지 갑니다.

**원본을 멈추기 전 확인** — 하나라도 걸리면 `error` 이벤트(`pre-flight blocked: …`)로 끝나고 원본은 그대로 돌아갑니다:
1. 사전 점검(`migrate/preflight`와 같음)에 차단이 없다 — 메시지에 차단 코드(중개면 `<코드>: <이유>`)
2. 대상에 번들을 보낼 수 있다 — 아는 노드이고, 에이전트 대상이면 패널 CA가 복제 상태에 있어 HTTPS로 닿으며, 대상에 서명할 키가 있다
3. 대상이 사전 점검에 답했다 — `target-unreachable`은 보고서에서는 경고지만 여기서는 거부입니다(대상의 디스크·포트·기존 스택을 확인하지 못했으므로)
4. (중개) 원본 에이전트에 HTTPS로 닿고 서명할 수 있다

- **인증 필요**: 예
- **매니저 전용** — 에이전트에는 이 라우트가 없습니다
- **Docker**: Docker에 연결할 수 없는 노드(소켓이 없음)는 `503 DOCKER_UNAVAILABLE`. 에이전트의 스택을 중개하는 매니저는 예외입니다
- **응답 형식**: `text/event-stream` (표준 JSON 응답이 아님)

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `project` | 소스 스택(프로젝트) 이름 |

**Request Body:**
```json
{
  "targetNodeId": "node-b",
  "disposition": "retain",
  "overwriteAcked": false,
  "acknowledgedRisks": [],
  "rateLimitMbps": 0
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `targetNodeId` | string | 예 | 이관 대상 노드 ID |
| `disposition` | string | 예 | 이관 성공 후 소스 처리: `retain` \| `delete` \| `clone` |
| `overwriteAcked` | boolean | 아니오 | 대상에 이미 있는 같은 id의 스택·볼륨 덮어쓰기 승인 (기본 `false`). 대상은 이 값을 보내는 매니저의 정책 헤더로 받습니다 |
| `acknowledgedRisks` | string[] | 아니오 | 운영자가 승인한 위험 계층 항목(`privileged`, 호스트 네임스페이스, docker.sock 등) — 사전 점검의 `compose-risky` 경고가 나열한 문장 그대로 (기본: 없음, 아무것도 승인하지 않음). 대상은 원본이 에이전트일 때만 이 목록을 보며, 번들의 compose와 resolved 문서에서 찾은 위험 항목 가운데 목록에 없는 것을 모두 이름 대어 `COMPOSE_RISKY`로 거부합니다(원본은 다시 켜짐). 매니저의 스택은 만들 때 위험 계층을 거쳤으므로 금지 계층만 검사합니다 |
| `rateLimitMbps` | number | 아니오 | 전송 대역폭 상한(MB/s). 0 또는 미지정 = 무제한. (v0.51.0) |

**disposition 의미:**
| 값 | 동작 |
|----|------|
| `retain` | 소스는 정지 상태로 남김 (파일/볼륨 보존) |
| `delete` | 대상이 정상 확인된 **후** 소스 제거 |
| `clone` | 소스를 다시 실행 (소스·대상 양쪽 모두 실행) |

**Response:** SSE 스트림 (각 이벤트는 JSON)
```
data: {"phase":"preflight","message":"Running pre-flight checks...","done":false}

data: {"phase":"quiesce","message":"Stopping source stack...","done":false}

data: {"phase":"package","message":"Packaging stack (data + images)...","done":false}

data: {"phase":"transfer","message":"Transferring to target...","done":false}

data: {"phase":"finalize","message":"Applying source disposition (retain)...","done":false}

data: {"phase":"done","message":"Migration complete.","done":true}
```

이벤트 필드는 `{phase, message, done}`. 정상 진행 순서: `preflight` → `quiesce` → `package` → `transfer` → `finalize` → 종료 마커 `done`. 실패 시: 패키징/전송 단계 실패는 소스를 복구한 뒤 `rollback` 이벤트(`done:true`)를, 사전 점검 차단이나 그 외 실패는 `error` 이벤트(`done:true`)를 전송합니다. 전송 연결이 끊겼는데 대상에서 스택이 돌고 있으면 두 벌이 살아나지 않도록 원본을 멈춘 채 두고 `error`로 끝납니다.

> `transfer` 단계는 진행률 메시지를 주기적으로 전송합니다 — 예: `{"phase":"transfer","message":"Transferring to target... 512 / 2048 MiB (25%)","done":false}`

**중개(에이전트의 스택)의 스트림:** 이벤트 모양은 같습니다. `preflight`·`transfer`와 원본을 멈추기 전의 거부는 매니저가 보내고, `quiesce`·`package`와 마지막의 `finalize`→`done`·`rollback`·`error`는 원본 세션이 보낸 것을 출력 정리(`SanitizeOutput`)만 거쳐 그대로 전달합니다. 원본 세션의 `ready`는 전달하지 않습니다. 전송이 실패하면 매니저가 원인을 끝이 아닌 `transfer` 이벤트(`done:false`)로 먼저 보내고, 원본의 마지막 이벤트가 뒤따릅니다:
```
data: {"phase":"transfer","message":"transfer/restore failed: target status Bad Request: {…}","done":false}

data: {"phase":"rollback","message":"transfer/restore failed; source restarted: the manager reports that the target did not take the stack","done":true}
```
원본에 결과를 전하지 못하거나 원본의 스트림이 끝을 말하기 전에 끊기면 매니저가 직접 끝냅니다. 대상이 받았으면 `done`(`migrated to target (running); …`), 아니면 `error`입니다. 메시지는 대상에 대해 아는 것과 원본이 결과를 받았는지를 말하고 `— check the source`로 끝납니다 — 결과를 받지 못한 원본은 번들이 통째로 나간 적이 없을 때만 스택을 다시 켜므로, 대상이 받은 경우 원본의 스택은 멈춘 채이고 disposition은 적용되지 않습니다.

**사전 실패 (스트림 시작 전):**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_NAME` | 400 | 유효하지 않은 프로젝트 id |
| `INVALID_BODY` | 400 | 잘못된 요청 본문 |
| `INTERNAL_ERROR` | 400 | 클러스터 미활성 |
| `MISSING_FIELDS` | 400 | targetNodeId 누락 또는 유효하지 않은 disposition |
| `ALREADY_EXISTS` | 409 | 이 스택의 이관이 이미 진행 중 (중개면 이 매니저가 같은 에이전트의 같은 스택을 이미 옮기는 중) |

---

### GET /api/v1/docker/compose/migrate/target-info
**클러스터 내부 전용** — 이관 사전 점검 시 이관을 실행하는 매니저가 대상 노드의 사실(arch, 여유 공간, 사용 중 포트, 스택 존재 여부)을 조회하기 위해 노드 간(internal-proxy 인증)으로만 호출됩니다. 일반 클라이언트가 직접 호출하면 거부됩니다 (v0.43.0+).

- **인증**: 내부 프록시 전용 (`X-SFPanel-Internal-Proxy-V2`, 대상의 키로 서명). 외부 호출 시 403 `PERMISSION_DENIED`.
- **Docker**: Docker에 연결할 수 없으면(소켓이 없음) `503 DOCKER_UNAVAILABLE`

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 설명 |
|----------|------|------|------|
| `stackId` | string | 아니오 | 대상에 동일 id 스택 존재 여부를 확인할 스택 id |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "arch": "amd64",
    "freeBytes": 0,
    "dockerFreeBytes": 0,
    "sameDevice": true,
    "portsInUse": [8096],
    "stackExists": false,
    "stackRunning": false,
    "import_policy": 1
  }
}
```

- `dockerFreeBytes`: docker 스토리지 FS의 여유 바이트.
- `sameDevice`: stacks FS와 docker FS가 동일 디바이스인지 여부.
- `stackRunning`: 대상에 동일 id 스택이 실행 중인지 여부.
- `import_policy`: 이 대상이 `migrate-import`의 조건(덮어쓰기, 위험 계층 승인, 원본의 종류)을 보내는 매니저의 정책 헤더에서 받는다는 표시(`1`). 이 필드가 없는 이전 릴리스의 대상에는 에이전트의 스택을 보내지 않습니다(사전 점검의 `target-version` 차단).

---

### POST /api/v1/docker/compose/migrate-import
**클러스터 내부 전용** — 이관을 실행하는 매니저(원본이 매니저면 그 매니저, 에이전트면 중개하는 매니저)가 이관 번들(tar 스트림)을 대상 노드로 푸시하는 바이너리 릴레이 엔드포인트. 운영자가 직접 호출하는 용도가 아닙니다. `X-SFPanel-Migration-Sha256` 요청 헤더의 체크섬으로 번들을 검증한 뒤, compose 안전성 검증(원문 + .env 주입 후 resolved 재검증) → 정의 복원 → 이미지 `docker load` + 명명 볼륨/바인드 데이터 복원 → `up` → 헬스체크를 수행하며, 실패 시 부분 복원분을 정리합니다. 덮어쓰기 시 기존 정의(`.migbak`)와 기존 볼륨 데이터를 백업해 두고 실패하면 원복합니다. 동일 스택 동시 import 또는 공유 볼륨 동시 복원은 409로 거부합니다 (v0.43.0+, v0.50.0/v0.51.0).

- **인증**: 내부 프록시 전용 (`X-SFPanel-Internal-Proxy-V2`, 대상의 키로 서명). 외부 호출 시 403 `PERMISSION_DENIED`.
- **Docker**: Docker에 연결할 수 없으면(소켓이 없음) `503 DOCKER_UNAVAILABLE`
- **요청 헤더**: `X-SFPanel-Migration-Sha256` (번들 SHA-256 체크섬, 필수)와 아래의 정책 헤더
- **요청 바디**: 이관 번들 tar 스트림 (바이너리, 64 GiB까지). 첫 항목은 `manifest.json`이고 큰 데이터는 `volumes/`·`binds/`·`images/` 아래에 있습니다. 그 밖의 작은 항목(manifest, compose 파일, `.env`, 정의에 딸린 파일)은 하나에 16 MiB, 합쳐서 64 MiB까지입니다

**정책 헤더 (보내는 매니저가 정함):** 번들은 원본의 것이고 원본은 에이전트일 수 있으므로, 대상은 아래 조건을 번들이 아니라 보내는 매니저에게서 받습니다. 서명은 메서드와 경로만 덮지만, 이 요청에 서명할 수 있는 것은 대상의 키를 가진 매니저뿐입니다 — 에이전트는 다른 노드의 키가 없습니다.

| 헤더 | 값 | 의미 |
|------|----|------|
| `X-SFPanel-Migration-Policy` | `1` | 정책을 싣는다는 표시. 없으면 정책 이전 릴리스의 매니저가 보낸 것으로 보고, 덮어쓰기는 번들의 `overwrite`를 따르며 위험 계층은 승인된 것으로(스택을 만들 때 거쳤으므로), 원본은 매니저로 봅니다 |
| `X-SFPanel-Migration-Overwrite` | `true` \| `false` | 대상에 이미 있는 같은 id의 스택·볼륨을 바꿔도 되는지 (운영자의 `overwriteAcked`) |
| `X-SFPanel-Migration-Ack-Risks` | base64(JSON 문자열 배열) | 운영자가 승인한 위험 계층 항목의 문장 (`acknowledgedRisks`). 경로에 따옴표·쉼표·비ASCII가 있어도 그대로 전달되도록 base64로 싣습니다. 읽을 수 없는 값은 아무것도 승인하지 않습니다 |
| `X-SFPanel-Migration-Source-Kind` | `manager` \| `agent` | 원본의 종류. `manager`가 아닌 값은 모두 `agent`(더 엄격한 쪽)로 봅니다 |

**모든 원본:** compose는 금지 계층(`/etc/sfpanel`, `/var/lib/sfpanel`, `/root/.ssh`, `/etc/sudoers.d` 바인드)을 거부합니다(`400 COMPOSE_FORBIDDEN`). 매니저의 스택은 만들 때 위험 계층을 거쳤으므로 금지 계층만 검사합니다. 원문에 더해 .env 주입 뒤의 resolved 문서를 데이터 복원 전과 `up` 직전에 한 번씩 만들어 검사하며, 만들 수 없으면 무엇을 바인드하는지 모르므로 `400 COMPOSE_ERROR`(`resolved compose unavailable, so it cannot be checked: …`)로 거부합니다. 이미지 아카이브는 스택이 쓰는 태그만 설정할 수 있습니다 — `docker load`는 아카이브가 이름 붙인 태그를 모두 설정하므로, 다른 태그를 담은 아카이브는 적재하지 않습니다(다이제스트로 지정한 이미지는 태그가 없어야 함).

**원본이 에이전트일 때 더해지는 규칙** — 에이전트의 root가 이관으로 다른 노드의 root가 되지 않도록:
- compose의 위험 계층(`privileged`, 호스트 네임스페이스, docker.sock 등)은 항목마다 그 문장이 `Ack-Risks` 목록에 있어야 합니다. 없는 항목이 하나라도 있으면 그 항목을 모두 이름 대어 `400 COMPOSE_RISKY`. 원문과 .env 주입 뒤 resolved 문서를 같은 계층으로 검사합니다.
- 바인드 데이터는 스택 디렉터리 안으로만 복원합니다. 스택 밖(절대 경로) 바인드가 있는 스택은 그 바인드를 건너뛰지 않고 거부합니다(`500 COMPOSE_ERROR`, `restore data: the stack binds …, outside its own directory …`). 원본이 매니저면 지금처럼 보호된 시스템 경로 밖의 같은 절대 경로에 씁니다.
- 이미지는 대상에 없는 태그로, 또는 대상이 그 태그로 이미 가진 같은 이미지일 때만 적재합니다(같은 이미지면 적재를 건너뜀). 대상이 그 태그를 다른 이미지로 가지고 있으면 `409 ALREADY_EXISTS` — 그 태그를 쓰는 다른 스택이 다음 재시작에 에이전트의 이미지를 돌리게 되기 때문입니다. 대상에서 태그를 지우거나 바꾼 뒤 다시 시도합니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "status": "ok",
    "stackId": "jellyfin"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `PERMISSION_DENIED` | 403 | 내부 프록시 서명 없음 |
| `MISSING_FIELDS` | 400 | `X-SFPanel-Migration-Sha256` 없음 |
| `COMPOSE_ERROR` | 400 | 번들을 읽을 수 없음(`bundle: …` — 체크섬 불일치, 경로 이탈, 크기 상한 초과 등) 또는 번들에 compose 파일이 없음 |
| `INVALID_NAME` | 400 | 번들의 스택 id가 유효하지 않음 |
| `COMPOSE_FORBIDDEN` · `COMPOSE_RISKY` | 400 | compose 안전성 검사 거부(위의 계층). 해석할 수 없는 compose, 또는 `docker compose config`로 resolved 문서를 만들 수 없는 경우는 `COMPOSE_ERROR` |
| `ALREADY_EXISTS` | 409 | 같은 스택의 import가 진행 중, 공유 볼륨을 다른 이관이 복원 중, 같은 id 스택이 있는데 덮어쓰기 승인이 없음, 에이전트의 이미지 태그를 대상이 다른 이미지로 가짐 |
| `COMPOSE_ERROR` | 500 | 덮어쓰기 백업·정의 복원 실패, 데이터 복원 실패(`restore data: …` — 이미지 아카이브의 태그, 에이전트 스택의 스택 밖 바인드, 덮어쓰기 승인 없는 기존 볼륨 포함), `up` 실패, 헬스체크 실패. 부분 복원분은 정리됩니다 |
| `INTERNAL_ERROR` | 500 | 스테이징 디렉터리를 만들 수 없음 |

---

### GET /api/v1/docker/compose/:project/migrate-source/info
**클러스터 내부 전용** — 원본 세션의 첫 단계. 에이전트의 스택을 중개하는 매니저가 원본을 멈추기 전에, 사전 점검의 원본 쪽 사실을 그 노드에게서 받습니다. 원본 세션의 네 라우트는 모든 노드(에이전트 포함)에 있으며, 자기 스택만 다룹니다. 매니저에서도 운영자의 세션으로는 통과하지 못하고, 각 핸들러가 노드 간 서명을 직접 확인합니다.

- **인증**: 내부 프록시 전용 (`X-SFPanel-Internal-Proxy-V2`). 서명이 없으면 403 `PERMISSION_DENIED` (`migration sessions are cluster-internal only`) — 네 라우트 공통
- **Docker**: Docker에 연결할 수 없으면(소켓이 없음) `503 DOCKER_UNAVAILABLE` — 네 라우트 공통

**Response (200):**
```json
{
  "success": true,
  "data": {
    "session_version": 1,
    "node_id": "node-a1",
    "arch": "amd64",
    "ports": [8096],
    "has_system_bind": false,
    "has_external_volume": false,
    "has_abs_bind": false,
    "has_device": false,
    "estimated_bytes": 18874368,
    "estimated_docker_bytes": 536870912,
    "risky_findings": ["service \"web\" binds sensitive host path \"/var/run/docker.sock\" at \"/var/run/docker.sock\""]
  }
}
```

| 필드 | 설명 |
|------|------|
| `session_version` | 이 노드가 원본 세션을 서비스한다는 표시(`1`). 이 라우트가 없는(404) 이전 릴리스의 에이전트나 이 값이 없는 응답은 사전 점검의 `source-version` 차단이 됩니다 |
| `node_id`, `arch` | 이 노드의 ID와 CPU 아키텍처 |
| `ports` | 스택이 쓰는 호스트 포트 |
| `has_system_bind`, `has_external_volume`, `has_abs_bind`, `has_device` | 사전 점검 경고(`system-bind`, `external-volume`, `absolute-bind-write`, `device-required`)의 근거 |
| `estimated_bytes`, `estimated_docker_bytes` | 대상의 스택 루트에 놓일 크기(정의 + 바인드 데이터 + 여유)와 Docker 저장소에 놓일 크기(볼륨 + 이미지) |
| `risky_findings` | 스택이 요청하는 위험 계층 항목(대상의 `COMPOSE_RISKY` 거부와 같은 문장). compose 파일과 `.env`로 해석한 설정을 대상이 읽는 그대로 둘 다 읽고, 같은 항목은 한 번만 싣습니다. 없으면 필드가 없습니다. 사전 점검의 `compose-risky` 경고의 근거 |
| `forbidden_findings` | 스택이 요청하는 금지 계층 항목(대상의 `COMPOSE_FORBIDDEN` 거부와 같은 문장). `risky_findings`와 같은 두 문서를 같은 방식으로 읽습니다. 없으면 필드가 없습니다. 사전 점검의 `compose-forbidden` 차단의 근거 |

**에러 응답:** `INVALID_NAME` 400 (유효하지 않은 프로젝트 id), `COMPOSE_ERROR` 400 (스택 설정을 해석할 수 없음).

---

### POST /api/v1/docker/compose/:project/migrate-source
**클러스터 내부 전용** — 원본 세션(SSE). 매니저가 이끄는 이관의 원본 쪽 절반으로, 지금의 `migrate`처럼 잠금·정지·포장·마무리·되돌리기를 한 핸들러 안에서 합니다. 세션 내내 스택의 이관 잠금을 잡으므로 두 매니저가 같은 스택을 동시에 옮길 수 없습니다. 스택을 멈추고 번들을 만든 뒤 `ready`를 보내고, 매니저가 번들을 가져가(`…/bundle`) 결과를 알릴 때까지(`…/outcome`) 최대 2시간 기다립니다. 정지와 포장은 이 요청을 따라가므로, 매니저가 그 사이 떠나면 포장을 멈추고 원본을 다시 켭니다.

**Request Body:**
```json
{
  "targetNodeId": "node-b",
  "disposition": "retain",
  "overwriteAcked": false
}
```

`targetNodeId`와 `disposition`은 필수이고 `migrate`와 같은 뜻입니다. `overwriteAcked`는 번들의 manifest에만 기록됩니다 — 대상은 그 값을 매니저의 정책 헤더로 받습니다.

**Response:** SSE 스트림. 이벤트는 `migrate`와 같은 `{phase, message, done}`이고(`quiesce` → `package` → …), 번들이 준비되면 다음을 보냅니다:
```
data: {"phase":"ready","session":"5f0c…e9a1","sha256":"9b2d…","bytes":2147483648,"done":false}
```
`session`은 이 세션의 ID(16바이트 무작위 값의 hex)로, 번들과 결과 라우트의 `?session=`에 씁니다. 매니저의 결과에 따라 원본이 하는 일과 마지막 이벤트:

| 결과 | 원본 | 마지막 이벤트 |
|------|------|--------------|
| `imported` (대상이 스택을 돌림) | disposition 적용 — 매니저가 말한 뒤 스트림을 닫아도 적용함 | `finalize` → `done` |
| `failed` (대상이 받지 못함) | 스택을 다시 켬 | `rollback` (다시 켜지 못하면 `error`) |
| `unknown` (대상과의 연결이 끊겼는데 대상에서 스택이 돌고 있음) | 멈춘 채로 둠 | `error` |
| 없음 (매니저가 떠남, 스트림이 끊김, 이 패널이 멈춤, 2시간 지남) | 번들이 통째로 나간 적이 없으면 다시 켜고(`rollback`), 나갔으면 대상에서 스택이 돌 수 있으므로 멈춘 채로 두고 로그에 남김(`error`) | |

**사전 실패 (스트림 시작 전):** `INVALID_NAME` 400, `INVALID_BODY` 400, `MISSING_FIELDS` 400 (targetNodeId 누락 또는 유효하지 않은 disposition), `ALREADY_EXISTS` 409 (이 스택의 이관이 이미 진행 중).

---

### GET /api/v1/docker/compose/:project/migrate-source/bundle
**클러스터 내부 전용** — 준비된 세션(`?session=<id>`)의 번들을 `migrate-import`가 받는 그대로 보냅니다: `application/octet-stream`, `Content-Length`, `X-SFPanel-Migration-Sha256` 헤더. 중개하는 매니저는 `ready`가 알린 길이·체크섬과 다르면 대상에 보내지 않고, 받는 대로 대상에 흘려보냅니다(압축 없이 요청 — 패널의 gzip은 길이를 없앱니다). 마지막 바이트까지 연결에 넘기면 세션은 번들이 "통째로 나갔다"고 기록하며, 이것이 결과 없이 끝난 세션이 원본을 다시 켤지를 정합니다.

**에러 응답:** `NOT_FOUND` 404 (그런 세션이 없거나 다른 스택의 세션), `INVALID_REQUEST` 409 (세션이 끝남), `INTERNAL_ERROR` 500 (세션의 번들 파일이 없음).

---

### POST /api/v1/docker/compose/:project/migrate-source/outcome
**클러스터 내부 전용** — 세션(`?session=<id>`)에 대상이 스택을 어떻게 받았는지 알립니다. 세션마다 한 번만 받으며, 두 번째는 다른 결정으로 받지 않고 거부합니다.

**Request Body:** `{ "result": "imported" }` — `imported` | `failed` | `unknown`

**Response (200):** `{ "result": "imported" }`

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_BODY` | 400 | 잘못된 요청 본문 |
| `INVALID_VALUE` | 400 | `result`가 세 값 중 하나가 아님 |
| `NOT_FOUND` | 404 | 그런 세션이 없거나 다른 스택의 세션 |
| `INVALID_REQUEST` | 409 | 세션이 이미 결과를 받았거나 끝남 |

---

## 클러스터 — 추가 API

### GET /api/v1/cluster/overview
클러스터 개요 — 노드 목록 + 집계 메트릭 (Raft FSM 기반). 클러스터 미구성 시 빈 개요(`node_count:0`, 빈 배열)를 반환. 리더만 최신 상태를 보장하므로 팔로워는 503(또는 `stale` 플래그)으로 응답할 수 있습니다.

- **인증 필요**: 예

**Response (200):** `data`에 `{ name, node_count, leader_id, nodes[], metrics[], events[], stale, latest_version?, updating? }`. (실시간 갱신은 `/ws/cluster/overview` WebSocket 사용 — v0.31.0+.)

| 필드 | 설명 |
|------|------|
| `nodes[].addresses` | 그 노드에 닿을 수 있는 IP 전부(LAN·Tailscale): 등록 주소(gRPC 주소의 호스트)가 먼저, 예 `["192.0.2.10", "100.64.0.10"]`. 에이전트와 Tailscale 주소가 없는 매니저는 등록 주소 하나입니다. 리더가 15초 틱마다 매니저들이 알린 주소로 맞추고, 노드당 1분에 한 번까지 바꿉니다 — 모든 매니저가 온라인이고 이 목록을 아는 버전일 때만 씁니다. 호스트 이름으로 등록된 매니저는 그 이름 하나입니다. `GET /cluster/nodes`의 노드도 같습니다. `docs/specs/cluster-ops.md`의 "Managers on more than one network" |
| `latest_version` | 리더의 업데이트 확인기가 마지막으로 본 릴리스(앞 `v` 없음, 예: `"0.80.0"`). 업데이트 확인은 리더만 하므로 GitHub를 따로 부르지 않고 이 값과 노드 버전을 비교합니다. 확인기가 아직 릴리스를 보지 못했으면 필드가 없습니다. 이 필드를 모르는 예전 리더도 보내지 않습니다. 팔로워는 리더의 개요를 그대로 돌려주므로 같은 값이 옵니다 |
| `updating` | 클러스터 업데이트가 진행 중일 때만: 리더가 올리고 있는 버전(앞 `v` 없음). `POST /cluster/update` 참조 |
| `nodes[].silent_since` | 리더가 그 서버를 끊긴 것으로 볼 때만: 3분 넘게 신호가 없었고, 마지막 신호의 시각(리더의 시계). 신호는 하트비트와 매니저들의 도달 검사이고, 리더가 된 때부터 센다 — 막 바뀐 리더는 처음 3분 동안 아무 서버도 끊겼다고 하지 않는다. 그동안 `status`는 이 리더가 아직 듣지 못한 서버에 대해 클러스터에 적혀 있던 마지막 상태다(예전 리더는 `offline`이라 한다). `GET /cluster/nodes`에도 있다 |
| `events[]` | 최근 기록 20개, 새것부터 — `GET /cluster/events`와 같은 모양. 예전 리더는 보내지 않는다 |
| `nodes[].silent_dismissed` | 운영자가 그 끊김을 넘겼으면 `true` |

---

### POST /api/v1/cluster/token
참가 토큰 생성. 리더 전용 — 팔로워는 리더로 전달합니다. 토큰은 1회용이고 만든 리더의 디스크(`tokens.json`)에만 있어, 리더가 바뀌면 새로 만들어야 합니다.

- **인증 필요**: 예

**Request Body** (필드 모두 생략 가능):
```json
{ "ttl": "24h", "kind": "agent" }
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `ttl` | string | 아니오 | Go duration. 생략하거나 해석할 수 없으면 24시간. 0 이하이거나 720시간(30일)을 넘으면 400 |
| `kind` | string | 아니오 | 토큰이 들일 노드의 종류: `manager`(기본) 또는 `agent`. 다른 값은 400 |

읽을 수 없는 본문은 기본값으로 받지 않고 `400 INVALID_REQUEST`로 거부합니다 — 에이전트 토큰을 청한 요청이 매니저 토큰(가입하는 서버에 JWT 비밀·관리자 계정·CA 키를 넘긴다)을 받아서는 안 되기 때문입니다. 매니저가 32대이면 매니저 토큰은 `400 INVALID_REQUEST`, 에이전트가 `cluster.max_agents`대이면 에이전트 토큰은 `400 CLUSTER_MAX_AGENTS`입니다. 클러스터 CA 교체가 진행 중이면 `409 CLUSTER_CA_ROTATING`입니다 — 토큰의 지문(`ca_pin`)이 교체가 바꿀 CA를 가리키게 됩니다(`POST /cluster/rotate/ca`).

**Response (200):**
```json
{
  "success": true,
  "data": {
    "token": "…",
    "kind": "agent",
    "expires_at": "2026-10-21T09:00:00Z",
    "grpc_port": 3629,
    "advertise_address": "203.0.113.10",
    "ca_pin": "sha256:…"
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `kind` | string | 리더가 만든 토큰의 종류. 에이전트 이전 버전의 리더는 `kind`를 무시하고 매니저 토큰을 만들며 이 필드를 보내지 않습니다 — 요청한 종류와 다르면 그 토큰을 쓰지 마세요(CLI의 `cluster token --agent`는 출력하지 않고 실패합니다) |
| `advertise_address`, `grpc_port` | string, number | 가입 명령에 넣을 리더의 주소와 클러스터 gRPC 포트 |
| `ca_pin` | string | 클러스터 CA 공개키의 SHA-256(가입 명령의 `--ca`) |

---

### GET /api/v1/cluster/tokens
대기 중(pending)인 참가 토큰 목록 조회 (v0.19.0+). 값은 **마스킹**되어 반환되며 전체 토큰은 노출되지 않으므로 오발급된 초대를 사용 전에 무효화할 수 있습니다. 토큰은 리더 디스크에 존재하므로 팔로워에서 호출 시 리더로 프록시됩니다.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "tokens": [
      { "id": "string", "masked": "join-****…", "expires_at": "2026-06-04T00:00:00Z", "created_by": "admin", "kind": "manager" }
    ]
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `id` | string | 토큰 식별자 (revoke에 사용) |
| `masked` | string | 마스킹된 토큰 값 (전체 비노출) |
| `expires_at` | string | 만료 시각 |
| `created_by` | string | 발급한 사용자 |
| `kind` | string | 토큰이 들일 노드의 종류: `manager` 또는 `agent`. 종류가 생기기 전에 만든 토큰은 `manager`. 에이전트 이전 버전의 리더는 보내지 않습니다 |

전환(`POST /cluster/nodes/:id/convert`)과 승격(`…/promote`)이 그 노드에 묶어 만든 토큰(30분)도 이 목록에 나오고 같은 방법으로 폐기됩니다. 묶였다는 것은 목록에 나오지 않습니다. 묶인 토큰은 그 노드 ID로만, 그 노드의 패널·gRPC 주소가 묶인 IP에 있을 때만 쓸 수 있으며, 다른 노드나 다른 주소의 가입은 토큰을 소모하지 않고 `this join token was not made for this node at this address`로 거부됩니다.

---

### DELETE /api/v1/cluster/tokens/:id
대기 중인 참가 토큰 폐기 (v0.19.0+). 리더 전용 — 팔로워는 자동 프록시.

- **인증 필요**: 예
- **Path**: `id` — `GET /cluster/tokens`의 `tokens[].id`

**Response (200):** `{ "revoked": "<id>" }`

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터 미구성, `id` 없음 |
| `NOT_FOUND` | 404 | 그 `id`의 대기 중인 토큰이 없음 — 목록을 받은 뒤 쓰였거나 만료된 것 포함 (`No pending join token has this id`). 예전에는 `401 INVALID_TOKEN`이어서 화면이 세션이 끝난 줄 알고 로그아웃했습니다 |
| `INTERNAL_ERROR` | 503 | 리더 없음(선출 중) |
| `INTERNAL_ERROR` | 500 | 폐기를 디스크에 저장하지 못함 |

---

### POST /api/v1/cluster/init
새 클러스터 초기화. CA 인증서를 생성하고 Raft를 부트스트랩합니다. 이미 클러스터에 참여 중이면 실패합니다.

- **인증 필요**: 예

**Request Body:**
```json
{
  "name": "sfpanel",
  "advertise_address": "192.168.1.10"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `name` | string | 아니오 | 클러스터 이름 (기본값: "sfpanel") |
| `advertise_address` | string | 아니오 | Advertise 주소. 미지정 시 자동 감지 |

gRPC 포트는 요청으로 정하지 않습니다: 이 서버 `config.yaml`의 `cluster.grpc_port`(없으면 API 포트 + 1)를 씁니다. 새 클러스터의 Raft는 항상 TLS입니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Cluster initialized successfully",
    "name": "sfpanel",
    "node_id": "node-abc123",
    "live": true
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `message` | string | 결과 메시지 |
| `name` | string | 클러스터 이름 |
| `node_id` | string | 이 노드의 ID |
| `live` | boolean | 재시작 없이 활성화 성공 여부 (`true`이면 즉시 사용 가능) |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 이미 클러스터에 참여 중 |
| `INVALID_REQUEST` | 400 | Advertise 주소를 감지할 수 없음 |
| `INTERNAL_ERROR` | 500 | 초기화 실패 또는 설정 저장 실패 |

---

### POST /api/v1/cluster/join
기존 클러스터에 참가. 리더 노드에 사전 검증(pre-flight) 후 참가를 수행합니다.

- **인증 필요**: 예

**Request Body:**
```json
{
  "leader_address": "192.168.1.5:3629",
  "token": "join-token-string",
  "ca_pin": "sha256:3f1c…",
  "advertise_address": "192.168.1.10"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `leader_address` | string | 예 | 리더 노드의 gRPC 주소 (host:port) |
| `token` | string | 예 | 참가 토큰 |
| `ca_pin` | string | 예 | 클러스터 CA 공개키(SPKI)의 sha256, `sha256:<hex>`. 리더의 토큰 화면과 `sfpanel cluster token`이 주는 값으로, 가입하는 노드는 이 값으로 리더 인증서를 검증합니다 |
| `advertise_address` | string | 아니오 | Advertise 주소. 미지정 시 리더 네트워크 기반 자동 감지 |

gRPC 포트는 init과 같이 이 서버 `config.yaml`의 `cluster.grpc_port`(없으면 API 포트 + 1)를 쓰고, 노드 이름은 이 서버의 호스트 이름입니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Joined cluster successfully",
    "cluster_name": "sfpanel",
    "node_id": "node-def456",
    "live": true
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `message` | string | 결과 메시지 |
| `cluster_name` | string | 참가한 클러스터 이름 |
| `node_id` | string | 이 노드에 할당된 ID |
| `live` | boolean | 재시작 없이 활성화 성공 여부 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 이미 클러스터에 참여 중 |
| `INVALID_REQUEST` | 400 | leader_address 또는 token 누락 |
| `INTERNAL_ERROR` | 502 | 리더 노드 연결 실패 (pre-flight 검증 실패) |
| `INTERNAL_ERROR` | 500 | 참가 실행 실패 |

---

### POST /api/v1/cluster/leave
클러스터에서 자발적으로 탈퇴. 리더에게 탈퇴를 통보한 후 로컬 클러스터 데이터를 정리하고 서비스를 재시작합니다. (로컬 노드 row에서 탈퇴 UI는 v0.19.0+.)

- **인증 필요**: 예
- **쿼리 파라미터**: `force` — 탈퇴 후 잔여 voter가 quorum을 형성할 수 없으면 탈퇴를 거부합니다. 리더는 각 매니저의 heartbeat 스트림으로, 다른 매니저의 heartbeat를 받지 않는 팔로워는 리더가 노드 기록에 남긴 상태(노드 목록과 같은 신선도)로 판단합니다. `?force=true`(CLI는 `sudo sfpanel cluster leave --force`)로 긴급 drain 시 오버라이드.

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Left cluster. Service restarting in standalone mode..."
  }
}
```

어떤 리더도 이 노드를 빼 주지 않았으면(리더를 모르거나, 닿지 않거나, 거절) 탈퇴는 그대로 진행되고, `message` 끝에 `Warning: no leader took this node out of the cluster: …`와 이 노드의 ID가 붙습니다. 다른 노드들은 여전히 이 노드를 목록에 두므로 리더에서 `sudo sfpanel cluster remove <node-id>`로 지워야 합니다. 같은 내용이 `warnings`에 코드로도 실립니다(`message`는 CLI와 예전 화면을 위해 그대로):

```json
"warnings": [
  {
    "code": "CLUSTER_LEAVE_UNACKNOWLEDGED",
    "message": "no leader took this node out of the cluster: … This node's ID is node-abc123.",
    "details": { "node_id": "node-abc123" }
  }
]
```

`warnings`는 리더가 빼 주지 않았을 때만 있습니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터가 구성되지 않음 |
| `CLUSTER_QUORUM` | 409 | 탈퇴 시 quorum 상실 (`?force=true`로 오버라이드) |
| `INTERNAL_ERROR` | 500 | 설정 저장 실패 |

---

### POST /api/v1/cluster/disband
전체 클러스터 해산. 실행은 리더가 하며, 다른 매니저에서 요청하면 리더로 전달됩니다. Raft는 에이전트를 모르므로 리더는 먼저 모든 에이전트를 제거하고, 온라인 에이전트가 그것을 들을 때까지 최대 15초 기다린 뒤 해산을 Raft로 복제합니다. 그러면 모든 매니저가 클러스터 데이터와 TLS 인증서를 정리하고 단독 모드로 재시작합니다.

- **인증 필요**: 예
- **쿼리 파라미터**: `force` — 리더가 해산을 복제하지 못하면(과반 상실) 기본은 503으로 거부하고, `?force=true`면 그 노드만 해산합니다. 리더가 아예 없을 때 `?force=true`는 리더로 전달하지 않고 요청을 받은 노드만 해산하며, 어느 에이전트에도 알리지 못하므로 전부 이름을 댑니다(`cluster-partition-runbook.md`의 "Forced local disband").

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Cluster disbanded. All nodes are restarting in standalone mode... These agents were not reached and need 'sudo sfpanel agent reset --yes' on each: agent-03"
  }
}
```

알리지 못한 에이전트(오프라인이었거나 시간 안에 듣지 못한 것)는 메시지 끝에 이름이 나오며, 각 서버에서 `sudo sfpanel agent reset --yes`가 필요합니다. 모두 알렸으면 메시지는 `Cluster disbanded. All nodes are restarting in standalone mode...`에서 끝납니다. 이름은 `warnings`에 코드로도 실립니다(강제 해산 포함, `message`는 그대로):

```json
"warnings": [
  {
    "code": "CLUSTER_AGENTS_NOT_REACHED",
    "message": "These agents were not reached and need 'sudo sfpanel agent reset --yes' on each: agent-01, agent-03",
    "details": { "agents": "agent-01, agent-03" }
  }
]
```

`warnings`는 알리지 못한 에이전트가 있을 때만 있습니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터가 구성되지 않음 |
| `INTERNAL_ERROR` | 503 | 리더 없음(선출 중) — 팔로워가 전달할 곳이 없음 (`?force=true` 없이) |
| `INTERNAL_ERROR` | 503 | 해산 전에 에이전트를 제거하지 못함 |
| `INTERNAL_ERROR` | 503 | 해산 복제 실패(과반 상실) — `?force=true`면 이 노드만 해산 |
| `INTERNAL_ERROR` | 500 | 설정 파일 경로를 모름 |

---

### POST /api/v1/cluster/leader-transfer
Raft 리더십을 지정한 노드로 이전. 실행은 리더가 하며, 팔로워에서 요청하면 리더로 전달된다. 팔로워가 자기 ID를 대상으로 주면 그 노드가 리더를 가져온다.

- **인증 필요**: 예

**Request Body:**
```json
{
  "target_node_id": "node-abc123"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `target_node_id` | string | 예 | 리더십을 이전할 대상 노드 ID |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "message": "Leadership transfer initiated",
    "target_node_id": "node-abc123"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터 미구성 또는 target_node_id 누락 |
| `INTERNAL_ERROR` | 500 | 리더십 이전 실패 |

수동 이전은 리더의 자동 이전 대기(10분)를 시작하지 않습니다. 그래서 에이전트에 덜 닿는 매니저로 넘기면, 그 매니저가 30초 동안 리더였고 지난 10분 안에 스스로 넘긴 적이 없을 때 다음 틱에 더 많이 닿는 매니저에게 다시 넘깁니다(대개 1분 안). 그동안 그 매니저가 닿지 못하는 에이전트는 오프라인으로 보입니다(`docs/specs/cluster-ops.md`의 "Managers on more than one network").

---

### POST /api/v1/cluster/nodes/:id/convert
매니저를 **같은 노드 ID의 에이전트로 전환**합니다. 이름·라벨·가입 시각이 유지됩니다. 실행은 리더가 하며, 다른 매니저에서 요청하면 리더로 전달됩니다. 리더는 관문을 모두 확인한 뒤 그 노드에 묶인 에이전트 토큰(그 노드 ID와 그 노드의 IP에서만, 30분)을 만들고, 노드의 이름·라벨·가입 시각을 복제 상태(`converting/<id>`)에 남긴 다음 그 노드의 `POST /cluster/become-agent`를 부릅니다. 노드는 떠나기 전에 답하므로 `202`는 전환이 시작됐다는 뜻이고, 노드 목록에 그 노드가 에이전트로 다시 나타나면 끝난 것입니다. CLI: `sudo sfpanel cluster convert <node-id>`(서비스가 돌고 있는 매니저에서).

관문(아무것도 바꾸기 전에 모두 확인): 리더가 아닌 매니저일 것, 온라인이고 에이전트를 아는 릴리스일 것, 그 노드 없이도 남은 투표자가 정족수를 이룰 것, 에이전트가 지금 등록될 수 있을 것(프록시 비밀 전환 기록 뒤 5분, 다른 매니저가 모두 온라인이고 에이전트를 아는 릴리스, `cluster.max_agents` 여유), 에이전트로 쓸 이름·주소일 것(유효한 노드 이름, 클러스터가 아는 gRPC 주소가 IP:포트, 다른 노드가 같은 이름이나 IP를 쓰지 않음), 리더가 CA 키를 가질 것, CA 교체가 진행 중이지 않을 것, 그룹 작업 실행이 진행 중이지 않을 것(`409 TASK_RUN_ACTIVE`). 전환이 시작되는 동안에는 작업 실행이 `409 TASK_CLUSTER_CHANGING`으로 거부됩니다. 한 리더는 전환을 한 번에 하나씩 시작합니다. 순서와 실패했을 때는 `docs/specs/cluster-ops.md`의 "Converting a manager to an agent"를 보세요.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (202):**
```json
{
  "success": true,
  "data": {
    "message": "web-02 is leaving the cluster and joining it again as an agent",
    "node_id": "node-abc123"
  }
}
```

노드에 매니저일 때 만든 예약 백업이 있으면 `message` 끝에 `. Warning: the backups in /var/lib/sfpanel/backups were taken while this node was a manager and hold the cluster's secrets until they are rotated`가 붙고, 같은 문장이 `warnings`에 코드로도 실립니다(`message`는 그대로):

```json
"warnings": [
  {
    "code": "CLUSTER_MANAGER_BACKUPS",
    "message": "the backups in /var/lib/sfpanel/backups were taken while this node was a manager and hold the cluster's secrets until they are rotated"
  }
]
```

`warnings`는 그런 백업이 있을 때만 있습니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터 미구성 |
| `INTERNAL_ERROR` | 503 | 리더 없음(선출 중), 또는 전달받은 노드가 그새 리더가 아님 |
| `NOT_FOUND` | 404 | 그런 노드가 없음 |
| `CLUSTER_CONVERT_REFUSED` | 409 | 관문 거부(`message`에 이유) 또는 이 리더에서 다른 전환이 시작되는 중. 아무것도 바뀌지 않음 |
| `TASK_RUN_ACTIVE` | 409 | 그룹 작업 실행이 진행 중(`details.run_id`). 노드가 Raft를 떠나 재시작하므로 그 실행이 끝난 뒤 다시. 아무것도 바뀌지 않음 |
| `CLUSTER_CONVERT_REFUSED` | 502 | 노드가 거부함(`message`에 노드의 이유). 리더는 만든 토큰과 기록을 거둬들임 |
| `INTERNAL_ERROR` | 502 | 노드가 답하지 않음. 떠나는 중이어서 그 답이 끊겼을 수 있으므로 토큰을 남깁니다(그 노드만, 그 IP에서만 쓸 수 있음). 1분쯤 뒤 노드 목록을 보고, 아직 매니저면 다시 전환 |
| `INTERNAL_ERROR` | 500 | 클러스터 CA나 리더 자신의 기록을 읽지 못함, 토큰이나 기록을 만들지 못함 |

---

### POST /api/v1/cluster/become-agent
**클러스터 내부 전용** — 전환되는 매니저 쪽 절반. 리더의 `POST /cluster/nodes/:id/convert`가 부르며, 노드 간 서명이 있는 요청만 받습니다. 운영자의 세션으로 부르면 `403`이고, 전환은 리더에서 시작합니다.

**Request Body:**
```json
{
  "token": "…",
  "ca_pin": "sha256:…",
  "manager": "203.0.113.10:3629"
}
```

| 필드 | 설명 |
|------|------|
| `token` | 리더가 이 노드에 묶어 만든 에이전트 토큰 |
| `ca_pin` | 클러스터 CA 공개키의 SHA-256 (`sha256:<hex>`) |
| `manager` | 등록할 리더의 gRPC 주소 |

노드는 거부해도 아무것도 바뀌지 않는 동안 에이전트가 될 준비를 확인합니다: 클러스터가 아는 이 노드의 주소(gRPC 주소의 호스트, 없으면 `cluster.advertise_address`)가 이 서버의 IP인지, 패널 HTTPS를 준비할 수 있는지(꺼져 있으면 `agent join`처럼 관리형 인증서로 켬, 운영자 인증서면 `server.tls.ca_file` 필요), 그 인증서가 127.0.0.1과 그 IP에 대해 검증되는지. 그다음 `202`로 답하고, 그 뒤에 클러스터 관리자 계정을 로컬 계정으로 맞추고(떠나기처럼 비밀번호·2FA·복구 코드까지) → 클러스터를 떠나고 → 단독 패널 설정을 저장하고(새 JWT 키) → 매니저 파일과 자기 매니저 인증서(`node.crt`·`node.key`), `config.yaml.bak`·`sfpanel.db.bak`을 지우고 → 같은 ID로 에이전트 등록을 한 뒤 → 재시작합니다(`os.Exit(1)`, systemd의 `Restart=always`가 다시 띄움). 로컬 `admin` 계정은 에이전트로 부팅할 때 지웁니다(에이전트에는 로그인이 없음). 실패해도 재시작하며, 떠나기 전의 실패(계정을 맞추지 못함 포함)면 원래의 매니저로, 단독 패널 설정을 저장한 뒤의 실패(지우지 못한 파일, 거부된 등록)면 떠나기처럼 클러스터 계정으로 로그인되는 단독 패널로 돌아옵니다 — 거부된 등록이면 클러스터 키와 매니저 인증서가 남지 않고, 지우지 못한 파일이면 로그에 나온 파일만 남습니다. 그 서버에서 `agent join`으로 새 노드로 가입하며, 계정은 에이전트로 부팅할 때 지워집니다.

**Response (202):**
```json
{
  "success": true,
  "data": {
    "message": "This node is leaving the cluster to join it again as an agent",
    "warning": "the backups in /var/lib/sfpanel/backups were taken while this node was a manager and hold the cluster's secrets until they are rotated"
  }
}
```

`warning`은 매니저일 때 만든 예약 백업이 있을 때만 옵니다. 같은 토큰으로 다시 오면(리더의 노드 호출은 오류가 나면 한 번 다시 보냄) `202`와 `This node's conversion to an agent is under way`.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `PERMISSION_DENIED` | 403 | 노드 간 서명 없음 |
| `INVALID_REQUEST` | 400 | 클러스터 미구성; `token`·`manager` 누락 또는 `ca_pin` 형식 오류; 이 노드의 주소가 IP가 아니거나 이 서버의 주소가 아님(먼저 `PATCH /cluster/nodes/<node-id>/address`로 고침); 패널 HTTPS를 준비할 수 없거나 인증서가 검증되지 않음 |
| `CLUSTER_CONVERT_REFUSED` | 409 | 이 노드가 리더임(관문 뒤 리더가 됨), 또는 다른 토큰으로 전환이 이미 진행 중 |
| `INTERNAL_ERROR` | 500 | 설정 파일 경로를 모름 |

---

### POST /api/v1/cluster/nodes/:id/promote
에이전트를 **같은 노드 ID의 매니저로 승격**합니다. 이름·라벨·가입 시각이 유지됩니다. 실행은 리더가 하며, 다른 매니저에서 요청하면 리더로 전달됩니다. 리더는 관문을 확인한 뒤 그 에이전트에 묶인 매니저 토큰(30분)을 만들고 에이전트의 `POST /system/become-manager`를 부릅니다. 에이전트는 가입하기 전에 답하므로 `202`는 승격이 시작됐다는 뜻이고, 노드가 재시작해 매니저로 돌아오면 끝난 것입니다. 매니저가 된 노드는 리더가 그 Raft 포트(클러스터 gRPC 포트 + 1)에 닿고 그 Raft가 따라잡을 때까지 비투표자입니다. CLI: `sudo sfpanel cluster promote <node-id>`(서비스가 돌고 있는 매니저에서).

관문: 에이전트일 것, 온라인일 것, 매니저 자리가 남을 것(32대), 리더가 CA 키를 가질 것, 클러스터가 아는 그 에이전트의 gRPC 주소가 IP:포트일 것(토큰이 그 IP에 묶임), CA 교체가 진행 중이지 않을 것, 그룹 작업 실행이 진행 중이지 않을 것(`409 TASK_RUN_ACTIVE`). 승격이 시작되는 동안에는 작업 실행이 `409 TASK_CLUSTER_CHANGING`으로 거부됩니다. 순서와 실패했을 때, Raft 포트가 닫혀 있을 때는 `docs/specs/cluster-ops.md`의 "Promoting an agent to a manager"를 보세요.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (202):**
```json
{
  "success": true,
  "data": {
    "message": "agent-01 is joining the cluster as a manager under its own ID, and restarts as one",
    "node_id": "node-a1"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터 미구성 |
| `INTERNAL_ERROR` | 503 | 리더 없음(선출 중), 또는 전달받은 노드가 그새 리더가 아님 |
| `NOT_FOUND` | 404 | 그런 노드가 없음 |
| `CLUSTER_PROMOTE_REFUSED` | 409 | 관문 거부(`message`에 이유). 아무것도 바뀌지 않고 토큰도 만들지 않음 |
| `TASK_RUN_ACTIVE` | 409 | 그룹 작업 실행이 진행 중(`details.run_id`). 에이전트가 매니저로 재시작하므로 그 실행이 끝난 뒤 다시. 토큰을 만들지 않음 |
| `CLUSTER_PROMOTE_REFUSED` | 502 | 에이전트가 거부함(`message`에 에이전트의 이유). 토큰은 폐기됨 |
| `INTERNAL_ERROR` | 502 | 에이전트가 답하지 않음. 토큰은 폐기됩니다 — 요청을 먼저 받아 가입했다면 이미 매니저이고, 아니면 그 토큰으로 가입할 수 없습니다. 1분쯤 뒤 노드 목록을 보고, 아직 에이전트면 다시 승격 |
| `INTERNAL_ERROR` | 500 | 클러스터 CA나 리더 자신의 기록을 읽지 못함 |

---

### POST /api/v1/system/become-manager
**에이전트 전용, 클러스터 내부** — 승격되는 에이전트 쪽 절반. 리더의 `POST /cluster/nodes/:id/promote`가 그 에이전트의 키로 서명해 부릅니다. 에이전트는 `/cluster` 라우트를 두지 않으므로 `/system` 아래에 있으며, 매니저와 단독 패널에는 이 라우트가 없습니다. 에이전트의 다른 라우트처럼 매니저가 서명하지 않은 요청은 `401 MISSING_TOKEN`입니다.

**Request Body:** `become-agent`와 같은 `{ "token", "ca_pin", "manager" }` — `token`은 리더가 이 에이전트에 묶어 만든 매니저 토큰입니다.

에이전트는 `202`로 답하기 전에, 될 매니저가 Raft를 묶을 자리 — `cluster.advertise_address`의 Raft 포트(클러스터 gRPC 포트 + 1) — 에서 들을 수 있는지 확인합니다. 그 포트를 다른 것이 쓰면, 리더가 매니저로 기록한 노드가 클러스터 없이 뜨게 되기 때문입니다. 답한 뒤에는 이전 매니저 시절의 파일(`ca.key`, Raft 저장소·스냅샷, `tokens.json`, `proxy-secret.json`, `peers.json`, `peers.info`)을 지우고 → 같은 ID와 이름으로 매니저 가입(리더가 에이전트 기록을 매니저 비투표자로 바꾸고 에이전트 키를 복제 상태에서 지움) → `agent.key`·`agent-state.json`을 지우고 → 재시작합니다(`os.Exit(1)`). 실패해도 재시작하며, 가입 전의 실패나 리더가 거부한 가입이면 원래의 에이전트로 돌아옵니다.

**Response (202):** `{ "message": "This node is joining the cluster as a manager" }` — 같은 토큰으로 다시 오면 `202`와 `This node's promotion to a manager is under way`.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `MISSING_TOKEN` | 401 | 매니저의 서명 없음 (에이전트의 모든 라우트와 같음) |
| `INVALID_REQUEST` | 400 | `token`·`manager` 누락 또는 `ca_pin` 형식 오류; Raft 포트를 advertise 주소에서 열 수 없음 |
| `CLUSTER_PROMOTE_REFUSED` | 409 | 이 노드가 에이전트가 아님, 또는 다른 토큰으로 승격이 이미 진행 중 |
| `INTERNAL_ERROR` | 500 | 설정 파일 경로를 모름 |

---

### POST /api/v1/cluster/nodes/:id/dismiss-offline
일부러 꺼 둔 서버의 끊김을 넘깁니다. 목록과 홈, 알림이 그 서버를 끊겼다고 말하지 않습니다. 그 서버의 신호가 다시 오면 리더가 스스로 지우므로 다음 끊김은 새 일입니다. 리더가 아닌 매니저는 리더로 넘기고, 리더가 바뀌어도 남습니다(복제 상태).

- **인증 필요**: 예
- **Response (200)**: `{ "node_id": "<id>" }`
- 끊긴 서버가 아니면 **409 `ATTENTION_ITEM_GONE`**, 모르는 서버면 **404 `NOT_FOUND`**

### DELETE /api/v1/cluster/nodes/:id/dismiss-offline
넘긴 것을 되돌립니다. 응답은 위와 같습니다.

### PATCH /api/v1/cluster/nodes/:id/labels
노드 라벨 업데이트. 실행은 리더가 하며, 팔로워에서 요청하면 리더로 전달된다.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 노드 ID |

**Request Body:**
```json
{
  "labels": {
    "role": "worker",
    "region": "kr-1"
  }
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `labels` | object | 예 | 키-값 라벨 맵 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "node_id": "node-abc123",
    "labels": {
      "role": "worker",
      "region": "kr-1"
    }
  }
}
```


---

### PUT /api/v1/cluster/name
클러스터 이름 변경 (v0.78.6+). 이름은 Raft 공유 설정(`cluster_name`)에 저장되어 모든 노드의 상태·사이드바와 `sfpanel cluster status`에 반영된다. 각 노드 `config.yaml`의 `cluster.name`은 가입 당시 이름으로 남는다. 팔로워에서 요청하면 리더로 전달된다.

- **인증 필요**: 예

**Request Body:**
```json
{
  "name": "homelab"
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `name` | string | 예 | 새 이름. 앞뒤 공백은 제거되며 1~64자, 제어 문자(줄바꿈·ESC 등) 불가 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "name": "homelab"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터 미구성 또는 잘못된 본문 |
| `INVALID_NAME` | 400 | 이름이 비었거나 64자 초과, 또는 제어 문자 포함 |
| `INTERNAL_ERROR` | 503 | 리더 없음 (선출 중) |
| `INTERNAL_ERROR` | 500 | 저장 실패 |
---

### PATCH /api/v1/cluster/nodes/:id/address
노드 API 및 gRPC 주소 업데이트. 리더 노드에서만 실행 가능.

- **인증 필요**: 예

**Path Parameters:**
| 파라미터 | 설명 |
|----------|------|
| `id` | 노드 ID |

**Request Body:**
```json
{
  "api_address": "192.168.1.10:3628",
  "grpc_address": "192.168.1.10:3629"
}
```

> `api_address`는 스킴 없는 `호스트:포트` 형태로 저장합니다. `https://` 접두사를 넣어도
> **무시하고 제거**합니다 — 피어를 HTTP로 부를지 HTTPS로 부를지는 해당 노드의 패널 CA가
> 복제 상태에 있는지로 판단합니다. (예전에는 접두사를 존중하도록 되어 있었으나, 부팅 10초 뒤
> `verifySelfAddress`가 스킴 없는 형태로 덮어쓰기 때문에 실제로는 동작한 적이 없습니다.)

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `api_address` | string | 예 | 새 API 주소 (URL) |
| `grpc_address` | string | 예 | 새 gRPC 주소 (host:port) |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "node_id": "node-abc123",
    "api_address": "https://192.168.1.10:3628",
    "grpc_address": "192.168.1.10:3629"
  }
}
```

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터 미구성 또는 노드 ID 누락 |
| `MISSING_FIELDS` | 400 | api_address 또는 grpc_address 누락 |
| `INTERNAL_ERROR` | 500 | 주소 업데이트 실패 |

---

### POST /api/v1/cluster/panel-ca
노드의 **패널 CA 인증서**(공개분)를 Raft FSM 복제 상태에 기록합니다. 리더에서만 적용되며,
팔로워는 자신을 대신해 적용해 달라고 리더에게 이 엔드포인트를 호출합니다.

- **인증 필요**: 예 (클러스터 내부 프록시 경로)

**Request Body:**
```json
{
  "node_id": "<node-uuid>",
  "ca_cert": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n"
}
```

**왜 이런 모양인가**: FSM 쓰기는 리더만 가능한데 패널 CA는 노드마다 다릅니다. 리더로 선출된 적 없는
노드는 자기 인증서를 영영 게시할 수 없으므로, 주소 수정(`PATCH .../address`)과 같은 위임 구조를 씁니다.

**검증**: `ca_cert`를 파싱해 **CA 인증서가 아니면 거부**합니다 (리프 인증서·개인키·비-PEM 모두 400).
여기에 들어온 값은 다른 노드들의 신뢰 앵커가 되므로, 형식 검증이 유일한 방어선입니다.

**Response (200):** `{"node_id": "<node-uuid>"}`
**Errors**: 리더가 아니면 503, 알 수 없는 노드면 404, 인증서가 부적합하면 400

### GET /api/v1/cluster/interfaces
클러스터 초기화 시 Advertise Address 선택을 위한 네트워크 인터페이스 목록. 활성(UP) 상태의 비-루프백 인터페이스만 반환.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "interfaces": [
      {
        "name": "eth0",
        "address": "192.168.1.10"
      },
      {
        "name": "wlan0",
        "address": "192.168.1.20"
      }
    ]
  }
}
```

---

### POST /api/v1/cluster/update
클러스터 전체 SFPanel 업데이트 오케스트레이션 (리더 전용). 리더가 최신 릴리스를 한 번 조회한 뒤 **에이전트 물결 → 다른 매니저 한 대씩 → 리더** 순서로 각 노드에 그 릴리스를 실은 `/api/v1/system/update?force=true`를 보내고, SSE 스트리밍으로 진행 상황을 실시간 전달합니다. 각 단계 안에서는 노드 이름순이고, 이미 그 릴리스인 노드는 요청하지 않으며, 리더의 하트비트로 오프라인인 노드는 건너뜁니다. 실패 판정, 실패하면 멈추는 규칙, 리더십 이전은 `docs/specs/cluster-ops.md`의 "Update orchestration"을 보세요.

리더에서만 실행되지만 어느 노드에서든 `?node=<리더 ID>`로 보낼 수 있고, 그 노드를 거친 중계는 2시간까지 이어집니다. 진행은 요청과 분리되어 있어 스트림이 끊겨도(중계하던 노드의 재시작, 탭 닫기) 끝까지 진행되며, 이미 진행 중이면 `409 UPDATE_IN_PROGRESS`를 반환합니다.

- **인증 필요**: 예
- **응답 형식**: `text/event-stream` (SSE)

**Request Body:**
```json
{
  "mode": "rolling",
  "wave_size": 2
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `mode` | string | 아니오 | `rolling`(기본값) 또는 `simultaneous`. 다른 값이나 읽을 수 없는 본문은 `rolling`입니다. 두 모드는 에이전트만 다르게 다룹니다 — `simultaneous`는 모든 에이전트를 한 물결로 보내고, 매니저는 어느 모드든 한 대씩입니다 |
| `wave_size` | number | 아니오 | `rolling`에서 한 물결에 함께 업데이트할 에이전트 수. 생략하거나 1보다 작으면 1. `simultaneous`에서는 쓰지 않습니다 |

**SSE 이벤트 예시** (에이전트 두 대를 한 물결로, 매니저 두 대):
```
data: {"overall":"started","mode":"rolling","total_nodes":4,"waves":1,"target":"v1.2.3"}

data: {"wave":1,"waves":1,"nodes":["agent-01","agent-02"]}

data: {"node_id":"node-a1","node_name":"agent-01","step":"updating","message":"Starting update..."}

data: {"node_id":"node-a1","node_name":"agent-01","step":"waiting","message":"Waiting for the node to restart on v1.2.3..."}

data: {"node_id":"node-a1","node_name":"agent-01","step":"online","message":"Back on v1.2.3"}

(agent-02, 그다음 manager-02도 같은 모양)

data: {"node_id":"node-m1","node_name":"manager-01","step":"transfer","message":"Transferring leadership to manager-02"}

data: {"node_id":"node-m1","node_name":"manager-01","step":"updating","message":"Updating this node..."}

data: {"overall":"complete","updated":4,"failed":0,"leader_restarting":true}
```

| SSE 필드 | 설명 |
|----------|------|
| `overall` | 실행 상태: 처음 `started`, 끝은 `complete` 또는 `error`. 릴리스 조회가 실패하면 `error` 하나만 옵니다 |
| `mode`, `total_nodes`, `waves`, `target` | `started`에만. `total_nodes`는 업데이트를 요청할 노드 수(물결의 에이전트 + 다른 매니저 + 리더 — 건너뛴 노드와 이미 그 릴리스인 노드는 빠짐), `waves`는 에이전트 물결 수, `target`은 리더가 조회한 릴리스 태그 |
| `wave`, `nodes` | 물결이 시작될 때(`waves`와 함께): 몇 번째 물결인지와 그 물결의 노드 이름 |
| `node_id`, `node_name`, `step`, `message` | 노드 이벤트. `step`: `skipped`(오프라인), `updating`, `waiting`(새 버전으로 답하기를 기다림), `online`(새 버전으로 돌아옴. `code`가 `current`면 처음부터 그 버전이라 건드리지 않음), `transfer`(리더가 리더십을 넘기는 중), `error`(그 노드의 실패) |
| `code`, `detail` | `step`이 `error`인 노드 이벤트에 실패의 이유: `unreachable`(요청이 닿지 않음), `refused`(`detail`: HTTP 상태), `too_old`(그 서버에서 직접 업데이트해야 함), `install`(`detail`: 그 노드의 업데이트가 낸 말, 영어), `unread`(최신이라고 답했지만 버전을 읽지 못함), `not_back`(4분 안에 돌아오지 않음), `rolled_back`(`detail`: 되돌아간 버전). `message`는 같은 이유의 영어 문장(옛 화면과 로그용) |
| `updated`, `failed` | `complete`와 `error`에(릴리스 조회 실패는 제외): 업데이트된 노드 수와 실패한 노드 수 |
| `leader_restarting` | `complete`에만: 리더가 자신을 업데이트해 지금 재시작하는지. `false`면 리더는 이미 그 릴리스여서 그대로입니다 |
| `message` | `error`에: 멈춘 이유 — `Wave 1 of 2 failed (agent-01): the update stopped, and no manager was updated`, `Rolling update stopped: manager-02 failed`, `Leadership could not be handed over (…): the leader was not updated`, `Leadership moved during the update: run it again on the new leader to finish`, `The leader's own update failed: …`, `Could not look up the latest release: …` |
| `code`, `nodes` | `overall`이 `error`일 때 멈춘 이유: `lookup`(최신 릴리스를 찾지 못함), `wave`(`nodes`: 실패한 에이전트 — 매니저는 건드리지 않음), `manager`(`nodes`: 실패한 매니저), `handover`(리더십을 받을 매니저가 없어 리더는 그대로 둠), `leader`(리더 자신의 업데이트 실패), `leader_moved`(그새 다른 매니저가 리더가 됨) |

진행 중인 동안 리더의 `GET /cluster/overview`와 `/ws/cluster/overview`의 스냅숏에 `updating`(올리는 버전, 예: `"1.2.3"`)이 있습니다. 시작하지 않은 화면과 스트림이 끊긴 화면도 이것으로 압니다. 리더가 리더십을 넘기고 자신을 업데이트하는 마지막 1분 남짓에는 새 리더가 이를 모르므로 없습니다.

**에러 응답 (스트림 시작 전):**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터가 구성되지 않음 |
| `INTERNAL_ERROR` | 503 | 리더가 아닌 노드에서 요청 |
| `UPDATE_IN_PROGRESS` | 409 | 클러스터 업데이트가 이미 진행 중 |
| `CLUSTER_CA_ROTATING` | 409 | 클러스터 CA 교체가 진행 중(노드를 재시작하면 단계 도중의 디스크로 돌아옴). 교체가 끝난 뒤 다시 |
| `TASK_RUN_ACTIVE` | 409 | 그룹 작업 실행이 진행 중(`details.run_id`). 업데이트가 그 실행의 단계 아래에서 노드를 재시작하므로 실행이 끝난 뒤 다시 |

---

### 클러스터 비밀 교체

클러스터의 비밀 넷 — JWT 키, 매니저 프록시 비밀, 에이전트 키, 클러스터 CA — 을 노드 재시작 없이 바꾸는 라우트입니다. 모두 리더에서 실행되며, 다른 매니저에서 요청하면 리더로 전달됩니다. 리더는 아무것도 쓰기 전에 그 교체가 바꾸는 노드가 모두 따라올 수 있는지 확인하고, 막히면 `409 CLUSTER_ROTATION_REFUSED`와 기다리는 노드를 이름·이유와 함께 답합니다(예: `the rotation was refused: a rotation waits for every node it changes to be online and run a version that follows it; waiting for peer-2 (offline), web-03 (0.79.0)`). CLI는 `sudo sfpanel cluster rotate jwt | proxy | agent-keys | ca [--phase-timeout D] | abort | status`(서비스가 돌고 있는 매니저에서)이고, 운영 순서와 단계별 설명은 `docs/specs/cluster-ops.md`의 "Rotating the cluster's secrets"를 보세요.

응답과 상태 어디에도 비밀(키·비밀 값·CA 개인키·인증서 PEM)은 실리지 않습니다. 비밀은 세대 번호로, CA는 공개키 지문(`sha256:<hex>`, 가입 명령의 `--ca`와 같은 형식)으로만 나옵니다.

다섯 개의 시작·중단 라우트가 함께 쓰는 에러 응답:

| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터 미구성 |
| `INTERNAL_ERROR` | 503 | 리더 없음(선출 중), 또는 전달받은 노드가 그새 리더가 아님 |
| `CLUSTER_ROTATION_REFUSED` | 409 | 관문 거부 또는 중단할 수 없음(`message`에 이유). 아무것도 바뀌지 않음 |
| `INTERNAL_ERROR` | 500 | 복제 상태에 쓰지 못함, 기록을 읽지 못함 |

---

### POST /api/v1/cluster/rotate/jwt
클러스터에 새 JWT 키를 줍니다. 모든 매니저(리더 포함)가 그 키로 바꾸면서 자기 노드의 세션을 모두 끝냅니다 — 갱신 토큰을 지우고, 키를 바꾸고, WS 티켓을 비웁니다. 이 요청을 보낸 운영자의 세션도 끝나므로 이 응답이 그 세션의 마지막 응답이고, 다시 로그인해야 합니다. 열린 터미널·로그 스트림은 끊지 않습니다. 에이전트에는 바뀌는 것이 없습니다.

관문: 다른 모든 매니저가 온라인이고 교체를 따라가는 릴리스(`jwt-rotation-v1`)일 것, 리더 자신이 새 키를 적용할 수 있을 것.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (200):**
```json
{
  "success": true,
  "data": {
    "generation": 1,
    "message": "The cluster has a new JWT key: every session has ended, this one included — sign in again"
  }
}
```

`generation`은 새 키의 세대입니다. 클러스터를 만들 때의 키가 0이고, 교체마다 1씩 오릅니다.

---

### POST /api/v1/cluster/rotate/proxy
매니저들이 서로에게 보내는 중계에 서명하는 내부 프록시 비밀을 바꿉니다. 바로 `202`로 답하고, 리더가 15초 틱마다 한 단계씩 진행합니다: `next`(모든 매니저가 새 비밀을 받아들이고 이전 비밀로 서명 — 모든 매니저가 온라인이고 하트비트로 새 세대를 받아들였다고 알릴 때까지, 기한 없음) → `switched`(모두 새 비밀로 서명하고 이전 비밀은 각 노드의 시계로 2분까지 받음 — 5분) → `done`(리더가 이전 비밀을 복제 상태에서 지움). 세션은 끝나지 않고 열린 연결도 끊기지 않습니다.

관문: 다른 모든 매니저가 온라인이고 교체를 따라가는 릴리스(`proxy-rotation-v1`)일 것, 처음 복제 비밀로 전환한 지 5분이 지났을 것, `switched` 단계가 아닐 것(`… is still accepted until <시각>`), 복제 상태의 기록을 읽을 수 있을 것. `next`에서 다시 시작하면 다음 비밀만 새로 바뀝니다(아직 아무도 그것으로 서명하지 않았음).

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (202):**
```json
{
  "success": true,
  "data": {
    "generation": 2,
    "message": "Every manager takes the new internal proxy secret, then all switch to it: follow it with GET /api/v1/cluster/rotation"
  }
}
```

---

### POST /api/v1/cluster/rotate/agent-keys
모든 에이전트에 새 키(매니저들이 그 에이전트에게 서명하는 키)를 줍니다. 바로 `202`로 답합니다. 각 에이전트는 다음 하트비트에서 리더와의 mTLS 연결로 새 키를 받고(지금 키로 만든 증명), 저장한 뒤 새 키로 만든 증명으로 확인합니다. 리더는 그 확인을 본 뒤에야 매니저들을 새 키로 바꾸고, 에이전트는 이전 키를 2분 더 받습니다. 오프라인 에이전트는 기다리지 않습니다 — 이전 키로 계속 동작하다가 돌아와 첫 하트비트에 옮기며, 그동안 상태의 `agent_keys.agents[].pending`이 `true`입니다. 다시 시작하면 새 세대가 앞 세대를 대신합니다.

관문: 다른 모든 매니저가 온라인이고 교체를 따라가는 릴리스(`agent-key-rotation-v1`)일 것, 온라인인 에이전트 가운데 이전 릴리스가 없을 것(이름·버전을 답함), 복제 상태의 기록을 읽을 수 있을 것.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (202):**
```json
{
  "success": true,
  "data": {
    "generation": 1,
    "message": "Every agent moves to a new key at its next heartbeat, an offline one once it is back: follow it with GET /api/v1/cluster/rotation"
  }
}
```

---

### POST /api/v1/cluster/rotate/ca
클러스터 CA를 바꾸기 시작합니다. 리더가 다음 CA(10년)를 만들고 바로 `202`로 답한 뒤, 모든 노드를 한 단계씩 옮깁니다: `trust`(모든 노드가 두 CA를 믿음) → `reissue`(다음 CA가 서명하고, 매니저는 자기 인증서를 직접, 에이전트는 리더에게 받아 다시 발급 — 리더가 모든 노드의 하트비트 연결에서 다음 CA의 인증서를 볼 때까지) → `promote`(다음 CA가 클러스터의 CA가 되고 모든 노드가 이전 CA를 뺌 — 모든 매니저와 온라인 에이전트가 다음 CA만 믿는다고 알릴 때까지) → `done`. `trust`·`reissue`가 기한 안에 끝나지 않거나 운영자가 중단하면 현재 CA를 지킨 채 되돌아갑니다(`rollback` → `drop` → `aborted`). `promote` 뒤에는 되돌리기가 없습니다.

관문: CA 교체가 진행 중이지 않을 것, 처음 복제 비밀로 전환한 지 5분이 지났을 것, 모든 노드(에이전트 포함)가 온라인이고 교체를 따라가는 릴리스(`ca-rotation-v1`)일 것, 리더의 `ca.crt`와 복제 상태의 CA가 지난 교체가 남긴 CA일 것, 단계 기한이 범위 안일 것, 클러스터 업데이트가 돌고 있지 않을 것, 그룹 작업 실행이 진행 중이지 않을 것.

진행 중에는 참가 토큰 생성(`POST /cluster/token`), 클러스터 업데이트(`POST /cluster/update`), 그룹 작업 실행(`POST /cluster/task-runs`, 다시 실행 포함)이 `409 CLUSTER_CA_ROTATING`, 전환·승격이 `409 CLUSTER_CONVERT_REFUSED`·`409 CLUSTER_PROMOTE_REFUSED`로 거부되고, 가입과 에이전트 등록도 거부됩니다. 끝난 뒤의 가입 명령은 새 CA의 지문(`ca_pin`)을 싣고, 그 전에 받은 가입 명령은 `the CA fingerprint does not match …`로 거부됩니다.

- **인증 필요**: 예

**Request Body** (생략 가능):
```json
{ "phase_timeout": "30m" }
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `phase_timeout` | string | 아니오 | `trust`·`reissue` 단계가 각각 걸릴 수 있는 시간(Go duration). 생략하면 30분. 5분~24시간 밖이면 `409 CLUSTER_ROTATION_REFUSED`, duration이 아니면 `400 INVALID_REQUEST` |

**Response (202):**
```json
{
  "success": true,
  "data": {
    "rotation": {
      "id": "6f1c…",
      "seq": 1,
      "phase": "trust",
      "old_pin": "sha256:…",
      "next_pin": "sha256:…",
      "started_at": "2026-10-29T09:00:00Z",
      "phase_at": "2026-10-29T09:00:00Z",
      "phase_timeout_seconds": 1800
    },
    "message": "The cluster CA is being replaced: follow it with GET /api/v1/cluster/rotation"
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `rotation.id`, `seq` | string, number | 교체의 ID와 기록 번호. 단계마다 `seq`가 하나씩 오르고, 다음 교체는 마지막 `seq`에서 이어집니다 |
| `rotation.phase` | string | `trust`, `reissue`, `promote`, `done`, `rollback`, `drop`, `aborted` |
| `rotation.old_pin`, `next_pin` | string | 현재 CA와 다음 CA의 지문 |
| `rotation.phase_at`, `phase_timeout_seconds` | string, number | 지금 단계가 시작된 시각과 `trust`·`reissue`의 기한(초) |
| `rotation.reason` | string | 되돌아갈 때만: 기한이 지나 막은 노드, 또는 `aborted by the operator` |

**에러 응답:** 위의 공통 표에 더해
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 읽을 수 없는 본문, duration이 아닌 `phase_timeout` |
| `UPDATE_IN_PROGRESS` | 409 | 클러스터 업데이트가 진행 중 |
| `TASK_RUN_ACTIVE` | 409 | 그룹 작업 실행이 진행 중(`details.run_id`). 실행의 노드 호출이 교체가 다시 발급하는 인증서 위로 다니므로 실행이 끝난 뒤 다시 |

---

### POST /api/v1/cluster/rotate/ca/abort
CA 교체를 멈추고 현재 CA를 지킵니다. `trust`에서는 `drop`으로(아직 옮긴 인증서가 없음), `reissue`에서는 `rollback`으로(다음 CA가 서명한 인증서를 모두 현재 CA로 되돌린 뒤 `drop`) 갑니다. 진행은 `GET /cluster/rotation`으로 봅니다. CLI: `sudo sfpanel cluster rotate abort`.

`409 CLUSTER_ROTATION_REFUSED`: `promote` 뒤(`the next CA is the cluster's already …` — 다른 노드가 이미 이전 CA를 뺐을 수 있음, 새 교체로 다시 옮김), 진행 중인 교체가 없음(`no CA rotation is in progress`), 이미 되돌아가는 중.

- **인증 필요**: 예

**Request Body:** 없음 (빈 POST)

**Response (202):** `data`에 `rotation`(위와 같은 모양, `phase`는 `drop` 또는 `rollback`, `reason`은 `aborted by the operator`)과 `message`.

---

### GET /api/v1/cluster/rotation
네 교체가 노드별로 어디에 있는지 보여 줍니다. 모든 노드의 하트비트를 듣는 리더만 답하므로 팔로워는 리더에게 묻고, 리더임을 확인하지 못하면 `503`입니다. 진행은 이것을 폴링해 봅니다. CLI: `sudo sfpanel cluster rotate status`.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "jwt": {
      "generation": 1,
      "rotated_at": "2026-10-29T09:00:00Z",
      "managers": [
        { "id": "node-m1", "name": "manager-01", "online": true, "generation": 1, "can_rotate": true }
      ]
    },
    "proxy": {
      "generation": 2,
      "phase": "next",
      "waiting": ["manager-02 (offline)"],
      "managers": [
        { "id": "node-m1", "name": "manager-01", "online": true, "generation": 2, "can_rotate": true }
      ]
    },
    "agent_keys": {
      "generation": 1,
      "started_at": "2026-10-29T09:10:00Z",
      "pending": 1,
      "agents": [
        { "id": "node-a1", "name": "agent-01", "online": true, "pending": true, "issued": true, "can_rotate": true }
      ]
    },
    "ca": {
      "current_pin": "sha256:…",
      "raft_tls": true,
      "rotation": {
        "id": "6f1c…", "seq": 2, "phase": "reissue",
        "old_pin": "sha256:…", "next_pin": "sha256:…",
        "started_at": "2026-10-29T09:20:00Z", "phase_at": "2026-10-29T09:21:00Z", "phase_timeout_seconds": 1800,
        "deadline": "2026-10-29T09:51:00Z",
        "waiting": ["agent-01 (still presents a certificate from the current CA)"],
        "nodes": [
          { "id": "node-a1", "name": "agent-01", "kind": "agent", "online": true,
            "trusts": ["sha256:…", "sha256:…"], "cert_ca": "sha256:…", "can_rotate": true }
        ]
      }
    }
  }
}
```

| 필드 | 설명 |
|------|------|
| `jwt.generation`, `rotated_at` | 클러스터 JWT 키의 세대(만들 때의 키는 0)와 마지막 교체 시각 |
| `jwt.managers[].generation` | 그 매니저가 쓰는 세대 — 리더는 자기 것, 나머지는 하트비트가 알린 것. 알리지 않았으면 없음 |
| `proxy.generation`, `phase`, `switched_at` | 프록시 비밀의 세대(재교체한 적 없으면 0, 처음의 복제 비밀 전환은 세지 않음), 단계(`next`·`switched`·`done`), 전환 시각 |
| `proxy.waiting` | `next`에서만: 전환을 막는 매니저와 이유 |
| `proxy.managers[].generation` | 그 매니저가 받아들이는 가장 새 세대 |
| `agent_keys.generation`, `started_at`, `pending` | 마지막으로 시작한 에이전트 키 교체(없으면 0)와 아직 옮기지 않은 에이전트 수 |
| `agent_keys.agents[].pending` | 매니저들이 아직 그 교체의 키로 서명하지 않음. 오프라인 에이전트도 나옵니다 |
| `agent_keys.agents[].issued` | 새 키를 받아 갔고 아직 확인하지 않음 |
| `ca.current_pin` | 클러스터 CA의 지문 — 교체 중에는 옮겨 가기 전의 CA |
| `ca.raft_tls` | Raft 포트가 TLS인지. `false`면 CA 교체가 Raft 포트에는 닿지 않습니다 |
| `ca.rotation` | 마지막 CA 교체(한 적 없으면 없음): `POST /cluster/rotate/ca`의 `rotation` 필드에 더해 `deadline`(`trust`·`reissue`에서 되돌아가는 시각), `waiting`(그 단계를 막는 노드와 이유), `nodes` |
| `ca.rotation.nodes[].trusts`, `cert_ca` | 그 노드가 믿는다고 알린 CA들과, 리더가 그 노드의 하트비트 연결에서 본 인증서를 서명한 CA(리더는 자기 파일로) |
| `can_rotate` | 그 노드의 릴리스가 그 교체를 따라가는지(온라인 여부는 `online`이 따로 말함) |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터 미구성 |
| `INTERNAL_ERROR` | 503 | 리더 없음, 또는 리더임을 확인하지 못함 |
| `INTERNAL_ERROR` | 500 | CA 교체 기록을 읽지 못함 |

---

## 그룹 작업 API (`/api/v1/cluster/tasks`, `/api/v1/cluster/task-runs`)

같은 단계(패키지·서비스·명령·파일·스택·재부팅·에이전트)를 여러 노드에 차례로 돌리는 작업의 정의와 실행입니다. 매니저 전용 `/cluster` 그룹에 있으며 에이전트에는 없습니다. 쓰기(정의의 생성·수정·삭제, Git 가져오기, 실행 시작·중지·다시 실행)와 미리 보기(실행의 미리 보기, Git 가져오기의 미리 보기)는 리더가 처리하고 다른 매니저에서 요청하면 리더로 전달됩니다. 목록·조회·검증·YAML 변환·진행 스트림·단계 출력은 요청을 받은 매니저가 자기 복제 상태에서 답합니다. 실행은 요청·브라우저와 떨어져 리더에서 돌고, 리더가 바뀌면 새 리더가 이어받습니다. 순서, 실패와 중지, 정족수·Proxmox, 다른 클러스터 작업과의 관문, 저장과 보관은 `docs/specs/cluster-ops.md`의 "Group tasks"를 보세요. 화면은 클러스터의 그룹 작업 탭이고, CLI는 없습니다.

- **인증 필요**: 예 (모두)
- 클러스터가 아니면 `400 INVALID_REQUEST`(`Cluster not configured`) — `POST /cluster/tasks/validate`와 `POST /cluster/tasks/format`만 예외
- 다른 매니저에서 전달된 쓰기가 도착하기 전에 리더가 바뀌면 `503 INTERNAL_ERROR`(`This node is not the cluster leader: retry in a few seconds`), 복제 상태를 읽거나 쓰지 못하면 `500 INTERNAL_ERROR`
- 막 뽑힌 리더는 이전 리더가 커밋한 기록을 모두 적용할 때까지(첫 배리어) 쓰기와 미리 보기(정의의 생성·수정·삭제, Git 가져오기와 그 미리 보기, 미리 보기, 시작, 중지, 다시 실행)에 `503 INTERNAL_ERROR`(`The cluster leader is catching up: retry in a few seconds`)로 답하고 아무것도 쓰지 않습니다 — 덜 따라잡은 상태로 판단하면 끝난 실행을 다시 `stopping`으로 덮거나 노드를 잡은 실행을 못 볼 수 있습니다. 보통 몇 초 안에 풀립니다
- 본문을 받는 라우트(`POST /tasks`, `POST /tasks/validate`, `POST /tasks/format`, `POST /tasks/import/preview`, `POST /tasks/import`, `PUT /tasks/:id`, `POST /task-runs/plan`, `POST /task-runs`, `POST /task-runs/:id/stop`, `POST /task-runs/:id/rerun`)는 본문이 1 MiB를 넘으면 핸들러 전에 `413`(Echo의 `{"message":"Request Entity Too Large"}`, 응답 봉투가 아님)
- `?node=<매니저 ID>`를 붙이면 다른 요청처럼 그 매니저로 중계되지만(미리 보기와 Git 가져오기는 5분, 스트림은 HTTP 릴레이 5분) 필요 없습니다: 어느 매니저든 같은 기록을 답합니다. `?node=`가 에이전트면 `409 CLUSTER_ROUTE_NOT_ON_AGENT`

### 작업 문서

작업은 YAML 문서 하나입니다(64 KiB, 단계 50개까지). 모든 문제를 줄 번호와 함께 한 번에 돌려줍니다.

```yaml
name: web security updates
description: 목록 갱신, 전체 업그레이드, nginx 재시작, 필요하면 재부팅
inputs:
  service: { label: 재시작할 서비스, default: nginx, required: true }
targets: { groups: [web], kinds: [agent], nodes: [] }
batch: 2
stop_on_failure: true
steps:
  - packages: { update: true, upgrade: all }
  - name: 웹 서버 재시작
    service: { name: "{{ service }}", action: restart }
  - command: { run: "nginx -t", timeout: 2m }
    continue_on_error: true
  - reboot: { only_if_required: true, wait: 10m }
```

| 키 | 설명 |
|----|------|
| `name` | 필수. 저장된 작업과 내장 작업을 통틀어 유일 |
| `description` | 선택 |
| `inputs` | 실행할 때 받는 값. 항목마다 `label`, `default`, `required`, `raw`(명령에 인용 없이 그대로 넣음). 이름은 영문자·숫자·`_`이고 `node`는 쓸 수 없음 |
| `targets` | 기본 대상. `groups`(노드 라벨 `group`의 값), `kinds`(`manager`·`agent`), `nodes`(노드 ID)의 합집합. 실행 요청이 통째로 바꿀 수 있음 |
| `batch` | 한 번에 돌리는 에이전트 수(기본 1). 매니저는 늘 한 대씩 |
| `stop_on_failure` | 기본 `true`. 실패한 노드가 있는 묶음 뒤로 새 묶음을 시작하지 않음 |
| `steps` | 단계 목록(1~50). 단계마다 종류 하나와 선택 항목 `name`·`continue_on_error` |

| 단계 | 키 |
|------|----|
| `packages` | `update`(목록 갱신) + `upgrade`(`all` 또는 이름 목록)·`install`·`remove` 중 하나까지 |
| `service` | `name`, `action`(`start`·`stop`·`restart`·`enable`·`disable`) |
| `command` | `run` 또는 `script`(여러 줄), `timeout`(기본 `10m`). root로 실행 |
| `file` | `path`(절대 경로), `content`, `mode`(8진수 3~4자리, 권한 비트만), `owner`(`user` 또는 `user:group`) |
| `stack` | `name`, `compose`, `up`(`true`면 `docker compose up -d`) |
| `reboot` | `only_if_required`(기본 `true`), `wait`(기본 `10m`) |
| `agent` | `name`(`zabbix` · `wazuh`). 그 노드에 Zabbix Agent 2나 Wazuh 에이전트를 설치하거나(없을 때) 이미 있는 것을 쓰고, 설정 파일의 연결값만 맞추고, 바뀐 것이 있거나 서비스가 `active`가 아니거나 지금 서버에 붙어 있지 않으면 다시 시작한 뒤(바뀐 것 없이 서비스가 시작·다시 읽는 중이면 다시 시작하지 않고 기다림) 실제로 서버에 붙는지 60초까지 확인 — 그때 서비스가 시작·다시 읽는 중이면 30초 더, Zabbix 서버가 이 호스트를 모른다고 답하는 중(`not_registered`)이면 에이전트의 다음 재시도를 기다려 모두 150초까지(7.0.22는 거절 뒤 60초 뒤에야 다시 묻는다). 실패 문장은 실제로 기다린 시간을 말함(`not connected after 2m30s: …`). 연결값과 서버 이름은 문서에 쓰지 않습니다 — 리더가 노드마다 `node_name`(그 노드의 이름)과 `settings`(클러스터의 연결값, 아래 "서버 에이전트 API")를 채워 보내고, 문서에 이 두 키를 쓰면 거부됩니다. 에이전트를 건드리지 않는 노드에서는 건너뜁니다(`SERVER_AGENT_SKIPPED`) |

`{{ 입력 }}`, `{{ node.name }}`, `{{ node.address }}`(클러스터가 그 노드에 닿는 첫 주소)는 노드마다 채웁니다. 명령에 들어가는 값은 `raw` 입력이 아니면 셸 인용을 거쳐 들어가는데, 그 인용은 셸이 단어를 읽는 자리에서만 한 단어가 됩니다. 그래서 명령 안의 참조는 인용 밖 맨 위 수준(`echo {{ x }}`, `--opt={{ x }}`, `X={{ x }}`)에만 둘 수 있고, 작은따옴표·큰따옴표, `$( )`·`$(( ))`·백틱·`${ }`, heredoc 본문, 주석 안의 참조는 그 줄 번호와 함께 거부됩니다(`400 TASK_INVALID`의 `problems`). 문자열 안에서 쓰려면 먼저 대입하고(`X={{ x }}`) `"$X"`로 씁니다. 검사가 따라가지 못하는 구문(`$'…'`, `$[…]`, `${…}` 안의 따옴표, `( )`·`$( )` 안의 `case`) 뒤의 참조도 거부되므로, 그때는 스크립트 앞쪽에서 대입합니다. `raw` 입력은 어디에 있든 검사하지 않습니다. 서비스 이름·파일의 경로·내용·소유자·스택의 이름과 compose 문서에는 인용 없이 그대로 들어갑니다. 패키지 목록의 참조 하나는 공백·쉼표로 나눠 여러 이름이 됩니다. `{{.Names}}` 같은 Go 템플릿(docker 등)은 참조가 아니어서 그대로 둡니다.

**내장 작업**(읽기 전용, 저장되지 않고 모든 매니저의 바이너리에 있음): `builtin/package-update`, `builtin/package-install`, `builtin/service-restart`, `builtin/command`(입력 `command`가 `raw` — 입력한 명령 줄 그대로), `builtin/reboot`(필요할 때만), `builtin/zabbix-agent`·`builtin/wazuh-agent`(`agent` 단계 하나, `stop_on_failure: false`). ID에 `/`가 있으므로 경로에서는 `builtin%2Fcommand`처럼 이스케이프합니다.

응답의 `task`(파싱된 작업)에서 `timeout`·`wait`는 나노초 단위 숫자입니다(Go `time.Duration`).

---

### GET /api/v1/cluster/tasks
작업 목록. 내장 작업이 먼저(`source.kind: "builtin"`, `read_only: true`), 그다음 저장된 작업이 이름순입니다. 문서는 싣지 않습니다.

**Response (200):**
```json
{
  "success": true,
  "data": [
    { "id": "builtin/command", "name": "명령 실행", "description": "…", "source": { "kind": "builtin" }, "read_only": true },
    { "id": "9c1e4b7a2d3f5e60", "name": "web security updates", "description": "…", "source": { "kind": "user" },
      "read_only": false, "updated_at": "2026-11-01T09:00:00Z", "updated_by": "admin" }
  ]
}
```

`source.kind`: `builtin`, `user`(패널에서 씀), `git`(Git에서 가져옴 — `repo`(`https://github.com/<owner>/<repo>`), `branch`, `path`(저장소 안의 파일 경로), `sha`(가져온 커밋)가 함께 있음. `POST /cluster/tasks/import`가 씀).

---

### GET /api/v1/cluster/tasks/:id
작업 하나. 목록 항목에 `yaml`(문서 원문)과 `task`(파싱된 작업, 파싱되지 않으면 없음)가 더해집니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `TASK_NOT_FOUND` | 404 | 그런 작업이 없음 |

---

### POST /api/v1/cluster/tasks/validate
문서를 검사만 합니다. 아무것도 쓰지 않으므로 받은 매니저가 답하고, 클러스터가 아니어도 답합니다.

**Request Body:** `{ "yaml": "name: …" }`

**Response (200):**
```json
{
  "success": true,
  "data": {
    "valid": false,
    "problems": [
      { "line": 12, "message": "unknown step kind \"comand\"; a step is one of packages, service, command, file, stack, reboot" }
    ],
    "task": null
  }
}
```

`line`은 1부터, `0`은 문서 전체. 문제가 없으면 `valid: true`, `problems: []`, `task`에 파싱된 작업.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 읽을 수 없는 본문 |
| `TASK_TOO_LARGE` | 400 | 문서가 64 KiB 초과 (`details.max_kib`: `"64"`) |

---

### POST /api/v1/cluster/tasks/format
작업 모델을 문서로 씁니다 — `validate`의 반대 방향입니다. 화면의 편집기는 단계 카드 보기에서 `validate`가 돌려준 `task`를 고치고, YAML 보기로 바꿀 때 이 라우트로 문서를 받습니다(웹에는 YAML 라이브러리가 없음). 아무것도 쓰지 않으므로 받은 매니저가 답하고(리더로 전달하지 않음), 클러스터가 아니어도 답합니다.

**Request Body:** `{ "task": { … } }` — `validate`가 돌려주는 `task`와 같은 모양(기간은 나노초 숫자)

**Response (200):**
```json
{
  "success": true,
  "data": { "yaml": "name: greet\ninputs:\n  who: {required: true}\nsteps:\n  - command:\n      run: echo {{ who }}\n" }
}
```

- `Parse`가 채우는 기본값과 같은 값은 쓰지 않습니다: `batch: 1`, `stop_on_failure: true`, 명령의 `timeout: 10m`, 재부팅의 `wait: 10m`·`only_if_required: true`. 기간이 `0`이거나 `batch`가 `0`이면 정하지 않은 것으로 보고 역시 쓰지 않습니다
- `upgrade_all`은 `upgrade: all`로, 입력값은 모델의 순서대로 맵으로, 여러 줄 문자열은 블록(`|`)으로(줄바꿈이나 탭으로 시작하는 값은 블록이 그대로 담지 못해 큰따옴표로), 기간은 `10m`·`1h30m`처럼 씁니다. 키 순서는 `name`, `description`, `inputs`, `targets`, `batch`, `stop_on_failure`, `steps`이고 단계는 `name`, `continue_on_error`, 종류 순입니다
- 유효한 작업이면 그 문서를 다시 검사한 결과가 같은 작업입니다. 유효하지 않은 모델(본문 없는 단계, 모르는 종류)도 문서로 쓰며, 문제는 그 문서를 `validate`하거나 저장할 때 나옵니다
- 주석과 원래 서식은 모델에 없으므로 돌아오지 않습니다
- 쓴 문서가 64 KiB를 넘어도 200으로 돌려줍니다. 다시 쓰면 들여쓰기가 바뀌어(들여쓰지 않은 목록이 들여써지는 등) 한도 바로 아래로 저장된 문서가 한도를 넘을 수 있는데, 이때 거부하면 편집기가 카드 보기에서 저장하지도, YAML 보기로 바꿔 줄이지도 못합니다. 그 문서를 저장(`POST /tasks`, `PUT /tasks/:id`)하거나 검사(`POST /tasks/validate`)하면 `400 TASK_TOO_LARGE`이므로, 편집기는 YAML 보기에서 줄인 뒤 저장합니다

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 읽을 수 없는 본문, 또는 `task`가 없음 |

---

### POST /api/v1/cluster/tasks
작업을 저장합니다(리더). 새 ID(16자리 hex)를 받고, 이름은 문서의 `name`입니다. 응답은 `GET /cluster/tasks/:id`와 같은 모양입니다.

**Request Body:** `{ "yaml": "name: …" }`

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 읽을 수 없는 본문 |
| `TASK_TOO_LARGE` | 400 | 문서가 64 KiB 초과 (`details.max_kib`) |
| `TASK_INVALID` | 400 | 문서에 문제가 있음. 문제 목록은 `error.details`가 아니라 응답의 `data.problems`(`[{line, message}]`)에 실림 |
| `TASK_NAME_TAKEN` | 409 | 다른 저장된 작업이나 내장 작업이 같은 이름 |

`TASK_INVALID` 응답:
```json
{
  "success": false,
  "data": { "problems": [ { "line": 3, "message": "\"name\" is required in the task" } ] },
  "error": { "code": "TASK_INVALID", "message": "The task document has problems" }
}
```

---

### PUT /api/v1/cluster/tasks/:id
저장된 작업의 문서를 바꿉니다(리더). 이름도 새 문서의 것이 됩니다. 이 작업으로 이미 시작한 실행은 시작할 때의 문서를 그대로 씁니다. 본문·응답·문서 오류는 `POST /cluster/tasks`와 같습니다.

**에러 응답:** `POST /cluster/tasks`의 표에 더해
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `TASK_NOT_FOUND` | 404 | 그런 작업이 없음 |
| `TASK_READ_ONLY` | 409 | 내장 작업, 또는 Git에서 가져온 작업(다음 가져오기가 바꾼 것을 되돌림) |

---

### DELETE /api/v1/cluster/tasks/:id
저장된 작업을 지웁니다(리더). Git에서 가져온 작업도 지울 수 있습니다. 그 작업의 실행 기록은 시작할 때의 문서를 따로 가지고 있어 그대로 남고, 다시 실행할 수도 있습니다.

**Response (200):** `{ "success": true, "data": { "id": "9c1e4b7a2d3f5e60" } }`

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `TASK_NOT_FOUND` | 404 | 그런 작업이 없음 |
| `TASK_READ_ONLY` | 409 | 내장 작업 |

---

### POST /api/v1/cluster/tasks/import/preview
GitHub 폴더의 작업 파일을 보여 줍니다(리더, 아무것도 쓰지 않음). 브랜치가 지금 가리키는 커밋을 정하고, 그 커밋에서 폴더를 한 단계만(하위 폴더로 내려가지 않음) 읽어 `.yaml`·`.yml` 파일마다 그 폴더에서 가져온 작업과 git blob SHA로 비교합니다. 파일 내용은 받지 않으므로 GitHub에 두 번 묻습니다(저장소가 없는지 브랜치가 없는지 가릴 때 한 번 더). GitHub만 지원합니다.

**Request Body:**
```json
{ "url": "https://github.com/acme/ops", "branch": "main", "path": "tasks", "token": "github_pat_… (선택)" }
```

- `url`: `https://github.com/<owner>/<repo>[.git]`
- `branch`: 비우면 `main`
- `path`: `""`(저장소 루트), 폴더, 또는 `.yaml`·`.yml` 파일 하나. 앞뒤의 `/` 하나는 무시
- `token`: 비공개 저장소일 때. GitHub에 `Authorization` 헤더로만 보내고 어디에도 저장·기록하지 않습니다(작업의 `source`, 로그, 응답, 오류 문장 모두). 다시 받을 때 다시 넣습니다

**Response (200):**
```json
{
  "success": true,
  "data": {
    "repo": "https://github.com/acme/ops", "branch": "main", "path": "tasks",
    "commit": "<40자리 커밋 SHA>",
    "files": [
      { "path": "tasks/web.yaml", "name": "web.yaml", "sha": "<blob>", "size": 812, "state": "new" },
      { "path": "tasks/db.yml", "name": "db.yml", "sha": "<blob>", "size": 433, "state": "changed", "task_id": "9c1e4b7a2d3f5e60", "task_name": "db backup" },
      { "path": "tasks/ok.yaml", "name": "ok.yaml", "sha": "<blob>", "size": 120, "state": "unchanged", "task_id": "…", "task_name": "…" },
      { "path": "tasks/big.yaml", "name": "big.yaml", "sha": "<blob>", "size": 90000, "state": "too_large" }
    ],
    "removed": [ { "task_id": "…", "task_name": "old", "path": "tasks/old.yaml" } ]
  }
}
```

- `state`: `new`(가져온 작업이 없음), `changed`(가져온 작업의 문서와 다름), `unchanged`(같음), `too_large`(64 KiB 초과, 가져올 수 없음). 가져온 작업이 있으면 `task_id`·`task_name`이 붙습니다
- 같은 작업이란 저장소(대소문자 무시)·브랜치·파일 경로가 같은 Git 작업입니다
- `removed`: 그 폴더(파일 하나를 지정했으면 그 파일)에서 가져왔는데 이 커밋에는 파일이 없는 작업. 가져오기는 지우지 않습니다 — 지우려면 `DELETE /cluster/tasks/:id`
- 응답에 문서는 싣지 않습니다(팔로워를 거친 응답은 4 MiB 아래여야 함)
- 가져오기는 이 `commit`을 그대로 보냅니다

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 읽을 수 없는 본문, GitHub URL이 아님, 경로·브랜치에 빈 마디·`.`·`..`·`\`·NUL, 또는 작업 파일이 50개 초과(`details.max`: `"50"`, `details.found`: 찾은 수) |
| `GIT_AUTH_FAILED` | 400 | GitHub가 토큰을 거부함(401), 또는 사용량 제한이 아닌 403 |
| `GIT_RATE_LIMITED` | 429 | GitHub 사용량 제한(익명은 시간당 60회). `details`: `reset_at`(RFC 3339 UTC), `limit`, `retry_after`(초) — GitHub가 알려 준 것만 |
| `GIT_REPO_NOT_FOUND` | 404 | 저장소 없음(토큰 없이 본 비공개 저장소도 같음) |
| `GIT_PATH_NOT_FOUND` | 404 | 그런 브랜치나 경로가 없음 |
| `GIT_CLONE_FAILED` | 500 | 그 밖에 GitHub에서 읽지 못함 |

---

### POST /api/v1/cluster/tasks/import
미리 보기에서 고른 파일을 가져옵니다(리더). 처음 가져올 때도 다시 받을 때도 이 라우트입니다.

**Request Body:**
```json
{ "url": "https://github.com/acme/ops", "branch": "main", "path": "tasks", "token": "…(선택)",
  "commit": "<미리 보기의 commit>", "files": ["tasks/web.yaml", "tasks/db.yml"] }
```

- `files`: 1~50개, 겹치지 않고, 모두 `path` 바로 아래의(또는 `path` 자신인) `.yaml`·`.yml` 파일
- **파일은 모두 `commit`에서 읽습니다**(`ref=<commit>`). 미리 보기와 가져오기 사이에 브랜치에 push가 있어도 운영자가 본 커밋의 내용만 들어옵니다
- 고른 파일을 **모두 먼저 읽고** 씁니다. 토큰 거부, 사용량 제한, 저장소 없음, 그 밖의 GitHub 실패면 아무것도 쓰지 않고 그 오류로 답합니다
- 파일마다 검사해 통과한 것만 씁니다. 통과하지 못한 파일은 `failed`에 각자의 코드로 실립니다(아래 표). 작업마다 따로 기록되므로, 도중에 리더가 바뀌면 그때까지 쓴 것은 남고 `503`으로 답합니다 — 다시 가져오면 같은 ID로 다시 씁니다
- 저장되는 작업: 이름은 문서의 `name`, 문서는 받은 바이트 그대로, `source`는 `{kind: "git", repo: "https://github.com/<owner>/<repo>", branch, path: 파일 경로, sha: commit}`, `read_only: true`. 저장소(대소문자 무시)·브랜치·경로가 같은 작업이 있으면 그 ID를 유지하고 문서와 `sha`를 바꿉니다
- 가져온 작업은 고칠 수 없고(`PUT`은 `409 TASK_READ_ONLY`), 지울 수는 있습니다

**Response (200):**
```json
{
  "success": true,
  "data": {
    "commit": "<40자리 커밋 SHA>",
    "imported": [
      { "id": "9c1e4b7a2d3f5e60", "name": "web", "source": { "kind": "git", "repo": "https://github.com/acme/ops", "branch": "main", "path": "tasks/web.yaml", "sha": "<commit>" },
        "read_only": true, "updated_at": "2026-11-01T09:00:00Z", "updated_by": "admin" }
    ],
    "failed": [
      { "code": "TASK_INVALID", "message": "line 3: unknown key \"bogus\"", "details": { "path": "tasks/db.yml", "line": "3" } }
    ]
  }
}
```

`imported`는 목록 항목과 같은 모양이고 문서는 싣지 않습니다. `failed`의 항목(`details.path`는 늘 있음):

| 코드 | details | 조건 |
|------|---------|------|
| `GIT_PATH_NOT_FOUND` | `path` | 그 커밋에 그 파일이 없음 |
| `TASK_TOO_LARGE` | `path`, `max_kib` | 64 KiB 초과 |
| `TASK_INVALID` | `path`, 문제가 있으면 `line` | UTF-8이 아닌 파일(UTF-16으로 저장한 파일 등), 또는 문서의 첫 문제(`message`가 `line N: …`) |
| `TASK_NAME_TAKEN` | `path` | 내장 작업이나 다른 작업(다른 브랜치에서 가져온 같은 이름 포함)이 같은 이름 |

**에러 응답:** 미리 보기의 표에 더해(50개 초과는 `files`의 수)
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | `commit`이 40자리 소문자 hex가 아님, `files`가 비었거나 겹치거나 `path` 바로 아래의 `.yaml`·`.yml`이 아님 — GitHub에 묻기 전에 거부 |

---

### POST /api/v1/cluster/task-runs/plan
미리 보기(리더). 실행이 노드를 도는 순서, 빠지는 대상과 이유, 각 노드가 자기에게 채워진 단계마다 내린 판정을 돌려줍니다. 아무것도 기록하지 않습니다. 노드에는 요청한 운영자의 이름으로 묻습니다(노드의 감사 행에 남음). 노드에 판정을 묻는 데(한 번에 16대, 노드마다 10초) 시간이 걸릴 수 있어 팔로워의 전달은 5분까지 기다립니다.

**Request Body:**
```json
{
  "task_id": "9c1e4b7a2d3f5e60",
  "inputs": { "service": "nginx" },
  "targets": { "groups": ["web"] },
  "batch": 2,
  "stop_on_failure": true,
  "confirmed": [1]
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `task_id` | string | 예 | 저장된 작업 ID 또는 `builtin/<이름>` |
| `inputs` | object | 아니오 | 입력 이름 → 값. 비거나 없으면 그 입력의 `default`. 작업에 없는 키는 버림. 값 하나 16 KiB, 작업의 입력을 합쳐 64 KiB까지(실행 기록에 실려 모든 매니저에 복제됨) |
| `targets` | object | 아니오 | `{groups, kinds, nodes}`. 주면 작업의 `targets`를 통째로 대신함 |
| `batch` | number | 아니오 | 1보다 작거나 없으면 작업의 `batch` |
| `stop_on_failure` | bool | 아니오 | 없으면 작업의 값 (미리 보기는 쓰지 않음) |
| `confirmed` | number[] | 아니오 | 운영자가 확인한 단계 번호(0부터). 미리 보기는 쓰지 않음 |
| `plan_id` | string | `confirmed`가 있으면 예 | 시작에서만: 그 확인을 내린 미리 보기 응답의 `plan_id`. 미리 보기는 쓰지 않음 |

**Response (200):**
```json
{
  "success": true,
  "data": {
    "waves": [
      [
        { "id": "node-a1", "name": "agent-01", "kind": "agent",
          "verdicts": [ { "step": 0 }, { "step": 1, "needs_confirm": true, "code": "SERVICE_CONFIRM_REQUIRED", "reason": "…" }, { "step": 2 }, { "step": 3 } ] },
        { "id": "node-a2", "name": "agent-02", "kind": "agent", "check_error": "…" }
      ],
      [ { "id": "node-m2", "name": "manager-02", "kind": "manager", "verdicts": [ … ] } ],
      [ { "id": "node-m1", "name": "manager-01", "kind": "manager", "leader": true,
          "verdicts": [ { "step": 0 }, { "step": 1 }, { "step": 2 }, { "step": 3, "refused": true, "code": "TASK_REBOOT_PVE_HOST", "reason": "…" } ] } ]
    ],
    "left": [
      { "id": "node-a3", "name": "agent-03", "kind": "agent", "reason": "busy", "run_id": "20261101-090000-0b7d2e" },
      { "id": "node-a4", "name": "agent-04", "kind": "agent", "reason": "outdated" }
    ],
    "plan_id": "0e6f…(64자리 hex)",
    "managers_not_ready": ["peer-3 (not heard from)"],
    "steps": [
      { "name": "update package lists", "kind": "packages" },
      { "name": "restart nginx", "kind": "service" },
      { "kind": "command" },
      { "kind": "reboot" }
    ]
  }
}
```

| 필드 | 설명 |
|------|------|
| `waves` | 차례로 도는 물결: 에이전트를 `batch`대씩 → 리더가 아닌 매니저 한 대씩 → 리더. 각각 이름순, 같으면 ID순. 돌 노드가 없으면 `null`(빈 배열이 아님) |
| `waves[][].leader` | 지금 리더. 리더는 자기 차례에 리더십을 다른 매니저 투표자에게 넘기고, 새 리더가 실행을 이어받음 |
| `waves[][].verdicts` | 노드의 판정(`step`은 0부터). `refused`(실행하면 그 단계가 실패 — Proxmox 호스트의 재부팅만은 건너뜀)와 `code`·`reason`, 또는 `needs_confirm`(그 단계 번호를 `confirmed`에 넣어야 통과) |
| `waves[][].check_error` | 노드가 판정을 주지 못한 이유 |
| `left` | 빠지는 대상과 `reason`: `offline`(리더의 실시간 하트비트로 오프라인), `outdated`(하트비트에 `tasks-v1` 없음 — 업데이트 필요), `step_unsupported`(작업 잡은 돌리지만 이 작업의 단계 종류를 모두 돌리지는 못함 — 지금은 `agent` 단계가 있는데 하트비트에 `server-agent-step-v1`이 없는 노드, 업데이트 필요), `unreachable`(이 리더가 닿지 못하는 에이전트), `busy`(진행 중인 다른 실행 `run_id`가 잡고 있음), `unknown`(`targets.nodes`의 ID가 어느 노드도 아님) |
| `plan_id` | 이 미리 보기가 보여 준 것의 이름: 작업 문서의 리비전(SHA-256), 작업에 정의된 입력의 값(준 그대로), 대상(준 것, 없으면 작업의 것)에 대한 SHA-256(hex). 단계를 확인하고 시작할 때 그대로 보냄 |
| `managers_not_ready` | 시작이 기다릴 매니저와 이유(`TASK_MANAGERS_NOT_READY`의 `details.managers`와 같은 문구). 작업에 `agent` 단계가 있으면 `server-agent-step-v1`이 없는 매니저도 — 리더가 자기 차례에 넘긴 리더십을 받은 매니저가 문서를 다시 읽어 실행을 이어 가기 때문. 없으면 생략 |
| `steps` | 이 미리 보기가 판정한 문서의 단계마다 `{name, kind}`(`GET /cluster/task-runs/:id`의 `steps`와 같은 모양). 이름 없는 단계는 `kind`만. `verdicts[].step`이 이 목록의 번호입니다 — 화면은 판정과 확인 문구를 미리 열어 둔 작업이 아니라 이것으로 붙입니다. 그사이 작업을 Git에서 다시 받았거나 다른 곳에서 고쳤을 수 있습니다 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 읽을 수 없는 본문 |
| `TASK_NOT_FOUND` | 404 | 그런 작업이 없음 |
| `TASK_INVALID` | 400 | 저장된 문서가 파싱되지 않음(`message`에 첫 문제와 줄) |
| `TASK_INPUT_MISSING` | 400 | 필수 입력에 값도 기본값도 없음 (`details.input`) |
| `TASK_TOO_LARGE` | 400 | 입력값 하나가 16 KiB 초과(`details.input`: 그 입력 이름, `details.max_kib`: `"16"`), 또는 작업의 입력값을 합쳐 64 KiB 초과(`details.input`: `"*"`, `details.max_kib`: `"64"`) |
| `TASK_TOO_MANY_TARGETS` | 400 | 대상이 200대 초과 — 빠지는 노드를 빼기 전에 셈 (`details.max`: `"200"`) |
| `SERVER_AGENT_NOT_CONFIGURED` | 400 | 작업에 `agent` 단계가 있는데 그 에이전트의 연결값이 저장되지 않음(Zabbix는 `server`·`server_active`, Wazuh는 `manager`) — `details.agent`, 노드에 묻거나 기록하기 전에 거부. 실행이 시작된 뒤 값이 지워지면 차례가 온 노드가 실패 |

---

### POST /api/v1/cluster/task-runs
실행을 시작합니다(리더). 본문은 미리 보기와 같고, 단계를 확인했으면(`confirmed`) 그 확인을 내린 미리 보기의 `plan_id`를 함께 보냅니다. 리더는 지금의 문서·입력·대상으로 `plan_id`를 다시 계산해 다르면 거부합니다 — 미리 보기 뒤에 작업이 바뀌었거나 다른 입력·대상을 보내면, 같은 단계 번호의 확인이 운영자가 보지 못한 단계를 통과시킬 수 있기 때문입니다. 확인한 단계가 없으면 `plan_id`는 필요 없습니다. 리더는 미리 보기처럼 순서를 정하고 빠질 대상을 빼되 노드에 판정을 다시 묻지 않습니다 — 미리 보기에서 거부된 단계는 실행 중 그 노드에서 실패합니다(Proxmox 호스트의 재부팅은 건너뜀). 시작 판정과 기록은 클러스터 업데이트·CA 교체·전환·승격과 같은 관문 하나 아래에서 이루어집니다. 기록한 뒤 `202`로 답하고, 실행은 요청과 떨어져 돕니다.

**Response (202):** `{ "success": true, "data": { "run_id": "20261101-091500-3fa2c1" } }`

실행 ID는 `YYYYMMDD-HHMMSS-<6자리 hex>`(UTC)라 시작 순으로 정렬됩니다. 실행은 머리 하나를 한 번에 써서 기록합니다: 노드별 기록은 그 노드의 차례가 와서 시작할 때 생기고, 그 전까지는 `pending`으로 보입니다(`GET /cluster/task-runs/:id`). 기록이 실패하면 아무것도 남지 않으므로 `503`의 "다시 시도"가 맞습니다. 실행 기록에는 작업에 정의된 입력만 남습니다. 입력값은 모든 매니저에 복제되고 이 API가 돌려주므로 비밀을 넣지 마세요(감사 로그와 패널 로그에는 남지 않음).

**에러 응답:** 미리 보기의 표에 더해
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | `confirmed`에 작업에 없는 단계 번호, 또는 `confirmed`가 있는데 `plan_id`가 없음(`confirmed steps need the preview's plan_id`) |
| `TASK_PLAN_CHANGED` | 409 | `confirmed`가 있고 `plan_id`가 지금의 작업·입력·대상과 맞지 않음(`the task, its inputs or its targets changed since the preview: preview again`). 미리 보기를 다시 |
| `TASK_MANAGERS_NOT_READY` | 409 | 리더 말고 모든 매니저가 온라인이고 `tasks-v1`을(작업에 `agent` 단계가 있으면 `server-agent-step-v1`도) 알려야 함. `details.managers`: 기다리는 매니저와 이유, 쉼표로 구분(`peer-2 (offline)`, `peer-3 (not heard from)`, `peer-4 (0.80.0)`) |
| `TASK_NO_TARGETS` | 400 | 남는 노드가 없음 |
| `TASK_TARGET_BUSY` | 409 | 남는 노드가 없고 그중 진행 중인 다른 실행이 잡은 노드가 있음, 또는 동시에 시작한 다른 실행이 먼저 기록됨 (`details.node_id`, `details.run_id`) |
| `TASK_REBOOT_BUSY` | 409 | 이 실행의 문서에 재부팅 단계가 있고 대상에 매니저가 있는데, 진행 중인 다른 실행도 그렇다(`details.run_id`: 그 실행). 매니저를 재부팅하는 실행은 한 번에 하나 — 각 실행이 정족수를 온라인 매니저로만 판단하므로 둘이 동시에 매니저를 하나씩 재부팅할 수 있기 때문. 에이전트만 재부팅하는 실행은 해당하지 않음 |
| `UPDATE_IN_PROGRESS` | 409 | 클러스터 업데이트가 진행 중 |
| `CLUSTER_CA_ROTATING` | 409 | 클러스터 CA 교체가 진행 중 |
| `TASK_CLUSTER_CHANGING` | 409 | 매니저를 에이전트로 전환하거나 에이전트를 승격하는 중 (`details.what`: `conversion` · `promotion`) |

---

### GET /api/v1/cluster/task-runs
모든 실행의 머리(노드별 기록 없이), 최신순. 받은 매니저의 복제 상태에서 답합니다. 실행이 끝날 때마다 리더가 정리해 최근 200개와 진행 중인 실행이 모두 남습니다.

---

### GET /api/v1/cluster/task-runs/:id
실행 하나: 머리와 노드별 기록, 그리고 실행한 문서의 단계 이름. `nodes`에는 실행의 모든 노드가 있습니다 — 차례가 아직 오지 않은 노드는 기록이 없으며 `{ "status": "pending" }`으로 채워 보냅니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "run": {
      "id": "20261101-091500-3fa2c1",
      "task_id": "9c1e4b7a2d3f5e60",
      "task_name": "web security updates",
      "rev": "5d41…",
      "inputs": { "service": "nginx" },
      "nodes": ["node-a1", "node-a2", "node-m2", "node-m1"],
      "waves": [["node-a1", "node-a2"], ["node-m2"], ["node-m1"]],
      "confirmed": [1],
      "batch": 2,
      "stop_on_failure": true,
      "status": "running",
      "started_by": "admin",
      "started_at": "2026-11-01T09:15:00Z"
    },
    "nodes": {
      "node-a1": {
        "status": "running",
        "steps": [
          { "status": "succeeded", "job_id": "20261101-091500-3fa2c1-0", "summary": "…", "changed": true,
            "started_at": "2026-11-01T09:15:01Z", "ended_at": "2026-11-01T09:16:40Z" },
          { "status": "running", "job_id": "20261101-091500-3fa2c1-1", "started_at": "2026-11-01T09:16:41Z" },
          { "status": "pending" },
          { "status": "pending" }
        ]
      },
      "node-m1": { "status": "pending" }
    },
    "steps": [
      { "name": "update package lists", "kind": "packages" },
      { "name": "restart nginx", "kind": "service" },
      { "kind": "command" },
      { "kind": "reboot" }
    ]
  }
}
```

| 필드 | 설명 |
|------|------|
| `run.status` | `running`, `handing_over`(리더가 자기 차례에 리더십을 넘기는 중), `stopping`(중지 요청됨), 끝: `succeeded`, `failed`, `stopped` |
| `run.reason` | 끝난 이유 또는 중지한 운영자(`stopped by <운영자>`), 정족수로 멈춘 경우 `quorum: …` |
| `run.force` | 강제 중지 |
| `run.stopped_by` | 실행을 멈춘 운영자, 또는 멈추는 중인 실행을 강제 중지로 바꾼 운영자. 강제 중지가 취소하는 잡의 노드 감사 행이 이 이름을 씀(없으면 `started_by`) |
| `run.rev` | 실행이 시작한 문서의 SHA-256. 작업을 고치거나 지워도 실행은 이 문서를 씀 |
| `run.rerun_of`, `start_at` | 다시 실행이면 원래 실행 ID와 노드별 시작 단계(0부터) |
| `run.ended_at` | 끝난 시각 |
| `nodes.<id>.status` | `pending`, `running`, `succeeded`, `failed`, `skipped`(정족수), `unknown`(결과를 모름), `stopped`(중지되었거나 차례가 오기 전에 실행이 끝남) |
| `nodes.<id>.reason` | 그 노드가 그렇게 끝난 이유 |
| `steps[].status` | `pending`, `starting`(잡 ID를 기록하고 노드에 보내는 중), `running`, `succeeded`, `failed`, `skipped`(`summary`: `quorum` · `Proxmox host` · 에이전트를 건드리지 않은 노드의 문장 `skipped: …`), `unknown`, `cancelled`(강제 중지) |
| `steps[].code`, `steps[].details` | 노드가 자기 규칙으로 건너뛴 단계(`skipped`)에만: 노드가 거부한 코드(`SERVER_AGENT_SKIPPED` · `TASK_REBOOT_PVE_HOST`)와 그 사실들(`SERVER_AGENT_SKIPPED`는 `agent`, `why`, 경우에 따라 `installed`·`version`·`os` — 미리 보기 판정의 `details`와 같음, 값마다 200바이트까지). 화면이 이것으로 운영자의 언어로 말하고, `summary`는 노드의 영어 문장 그대로. 예: `{"status": "skipped", "summary": "skipped: …", "code": "SERVER_AGENT_SKIPPED", "details": {"agent": "zabbix", "why": "legacy"}}` |
| `steps[].job_id` | 그 노드에서 그 단계를 돈 잡(`<실행 ID>-<단계>`) |
| `steps[].summary` | 노드의 한 줄 요약(200바이트까지). 다시 실행에서 건너뛴 단계는 `succeeded in run <ID>` |
| `steps[].changed` | 노드에서 무언가 바뀌었는지(명령은 늘 `true`, 내용·모드·소유자가 같았던 파일은 `false` 등) |
| `steps` (최상위) | 실행이 시작한 문서(`run.rev`)의 단계마다 `{name, kind}` — 작업을 고치거나 지운 뒤에도 그 실행의 것. 이름 없는 단계는 `kind`만. 그 리비전을 읽지 못하면 생략 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `TASK_RUN_NOT_FOUND` | 404 | 그런 실행이 없음(지워졌거나 잘못된 ID) |

---

### GET /api/v1/cluster/task-runs/:id/stream
실행의 진행을 SSE로 보냅니다. 받은 매니저가 자기 복제 상태에서 1초마다 읽어 바뀐 것만 보내며, 리더로 전달하지 않으므로 리더가 바뀌어도 이어집니다. 처음에 `snapshot`, 그다음 바뀐 노드 기록마다 `node`, 머리가 바뀌면 `run`, 15초 동안 보낼 것이 없으면 `: keepalive`, 실행이 끝나면(또는 기록이 지워지면) `end`를 보내고 닫습니다. 다시 붙으면 `snapshot`부터 다시 받습니다. 패널이 종료될 때는 스트림을 끊습니다. 이벤트 형식은 `docs/specs/websocket-spec.md`의 SSE 절을 보세요.

- **응답 형식**: `text/event-stream` (SSE)

**에러 응답 (스트림 시작 전):**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `TASK_RUN_NOT_FOUND` | 404 | 그런 실행이 없음 |

---

### POST /api/v1/cluster/task-runs/:id/stop
실행을 멈춥니다(리더). 새 단계를 시작하지 않고, 돌고 있는 잡은 노드에서 끝까지 돌게 둡니다. `force`면 돌고 있는 명령 잡을 취소하고(일시 유닛을 멈춤) 아직 일어나지 않은 재부팅을 취소합니다(타이머가 이미 울려 시스템이 내려가는 중(`systemctl is-system-running`이 `stopping`)이면 취소할 수 없어 잡은 `rebooting`으로 남고, 다음 부팅이 부팅 ID로 정리합니다). 패키지·서비스·파일·스택 단계는 강제 중지에도 끝까지 돕니다(apt를 끊으면 dpkg가 깨질 수 있음). 이미 `stopping`인 실행에 `force`를 보내면 강제 중지가 되고, 끝난 실행은 그대로 답합니다.

**Request Body** (생략 가능): `{ "force": true }`

**Response (200):** 실행의 머리(`GET /cluster/task-runs/:id`의 `run`). 방금 멈춘 실행은 `status: "stopping"`, `reason: "stopped by <운영자>"`, `stopped_by: "<운영자>"`. 멈추는 중인 실행을 강제로 바꾸면 `reason`은 처음 멈춘 운영자의 것이 남고 `stopped_by`가 강제로 바꾼 운영자가 됩니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 읽을 수 없는 본문 |
| `TASK_RUN_NOT_FOUND` | 404 | 그런 실행이 없음 |

---

### POST /api/v1/cluster/task-runs/:id/rerun
끝난 실행을 고른 노드에 대해 새 실행으로 다시 돌립니다(리더). 원래 실행이 시작한 문서(지금의 작업이 아님)와 입력값, 확인한 단계, `batch`를 그대로 씁니다(`plan_id`는 필요 없음). 물결 순서는 원래 실행에서 가져오지 않고 **지금의 클러스터로 다시 정합니다**: 에이전트를 `batch`대씩 → 리더가 아닌 매니저 한 대씩 → 리더. 그 사이 리더가 바뀌었으면 새 리더가 마지막이고, 승격된 노드는 매니저로 한 대씩 돕니다. 새 실행처럼 오프라인·`tasks-v1` 없음·단계 종류를 모름(`step_unsupported`)·닿지 않음·다른 실행이 잡은 노드는 빠집니다. 노드마다 **성공하지 못한 첫 단계부터** 돌고, 그 앞 단계는 `succeeded in run <원래 ID>`로 기록됩니다. 모든 단계가 성공한 노드는 처음부터 돕니다. 새 실행은 `POST /cluster/task-runs`와 같은 관문을 거칩니다.

- `?only=failed`: 성공하지 않은 모든 노드(실패·결과 모름·건너뜀·중지·시작 못 함). 본문은 읽지 않음
- 없으면 본문 `{ "nodes": ["node-a2", "node-a3"] }` — 원래 실행이 돌지 않은 ID는 버림

**Response (202):** `{ "success": true, "data": { "run_id": "20261101-093000-77c0d4" } }`

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | `only`가 `failed`가 아님, 읽을 수 없는 본문 |
| `TASK_RUN_NOT_FOUND` | 404 | 그런 실행이 없음 |
| `TASK_RUN_ACTIVE` | 409 | 원래 실행이 아직 진행 중 (`details.run_id`) |
| `TASK_NO_TARGETS` | 400 | 고른 노드가 원래 실행에 없거나, `only=failed`인데 모두 성공함, 또는 고른 노드가 모두 빠짐(오프라인·업데이트 필요·닿지 않음·클러스터에 없음) |
| `TASK_TARGET_BUSY` | 409 | 고른 노드가 모두 빠졌고 그중 진행 중인 다른 실행이 잡은 노드가 있음 (`details.node_id`, `details.run_id`) |
| `TASK_MANAGERS_NOT_READY` · `TASK_REBOOT_BUSY` · `UPDATE_IN_PROGRESS` · `CLUSTER_CA_ROTATING` · `TASK_CLUSTER_CHANGING` | 409 | `POST /cluster/task-runs`와 같음 |

---

### GET /api/v1/cluster/task-runs/:id/nodes/:node/steps/:n/output
한 노드에서 한 단계(`:n`, 0부터)를 돈 잡의 상태와 출력. 출력은 노드에만 있어 받은 매니저가 그 노드에 기록된 잡 ID로 묻습니다. `?skip=<바이트>`부터 최대 256 KiB를 주며, 다음에 물을 위치가 `next_skip`, 출력이 다 왔으면 `done: true`입니다. 출력은 로그처럼 걸러지고(`SanitizeLog`), 조각 경계는 글자·이스케이프 시퀀스·비밀을 가르지 않습니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "id": "20261101-091500-3fa2c1-2",
    "run_id": "20261101-091500-3fa2c1",
    "kind": "command",
    "status": "succeeded",
    "changed": true,
    "exit_code": 0,
    "summary": "exit 0",
    "output": "syntax is ok\n[sfpanel-task] exit=0\n",
    "next_skip": 35,
    "done": true,
    "started_at": "2026-11-01T09:17:02Z",
    "ended_at": "2026-11-01T09:17:03Z"
  }
}
```

잡 `status`: `running`, `rebooting`(재부팅을 예약하고 다음 부팅을 기다림), `succeeded`, `failed`, `interrupted`(패널이 멈춰 결과를 모름), `cancelled`.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 잘못된 단계 번호나 `skip` |
| `TASK_RUN_NOT_FOUND` | 404 | 그런 실행이 없음 |
| `TASK_JOB_NOT_FOUND` | 404 | 그 노드에서 그 단계를 돈 잡이 없음(이 매니저가 답함), 또는 노드가 잡을 이미 정리함(노드의 답 — 노드는 잡을 최근 200개, 30일까지 둠) |
| `CLUSTER_AGENT_AUTH_FAILED` | 502 | 에이전트가 이 매니저의 요청을 인증되지 않았다고 거부함(에이전트의 `401`). 브라우저가 `401`을 자기 세션 만료로 읽고 로그아웃하므로 그대로 보내지 않음 (`details.name`) |
| `INTERNAL_ERROR` | 502 | 매니저가 같은 이유로 거부함(그 매니저의 `401`) (`details.name`) |
| `CLUSTER_NODE_UNREACHABLE` | 502 | 노드가 답하지 않음 (`details.name`) |

그 밖의 노드 거부(예: `400 INVALID_REQUEST`, `500 DB_ERROR`)는 노드가 준 상태와 코드 그대로 옵니다.

---

### 노드의 작업 잡 (`/api/v1/task-jobs`, 클러스터 내부)

리더의 실행 엔진이 단계 하나를 노드에 "작업 잡"으로 보내는 라우트입니다. 매니저와 에이전트 모두에 있으며 노드 간 서명(`X-SFPanel-Internal-Proxy-V2`)이 있는 요청만 받습니다 — 운영자의 세션은 `403 TASK_JOB_CLUSTER_ONLY`. 매니저는 브라우저의 `?node=` 요청을 이 라우트로 중계하지 않고 같은 코드로 거부합니다: 실행의 관문과 감사를 건너뛰어 단계를 돌리지 못하게 하기 위해서입니다. 노드는 한 번에 잡 하나만 돌리고(`running`·`rebooting`인 잡이 노드를 잡으며, 기록이 `task_jobs` 표에 있어 패널 재시작에도 유지), 같은 잡 ID는 다시 만들지 않습니다. 잡 종류별 동작은 `docs/specs/cluster-ops.md`의 "The node's side: one job at a time"를 보세요.

| 메서드 | 경로 | 설명 |
|--------|------|------|
| POST | `/api/v1/task-jobs` | 잡 시작. 본문은 리더가 노드에 맞게 채운 단계(`tasks.JobSpec`: `id`=`<실행 ID>-<단계>`, `run_id`, `task`, `step`, `kind`, `confirmed`, 그리고 `kind`와 같은 이름의 설정 하나). 새 ID면 `201`, 이미 있는 ID면 `200`과 그 잡 |
| POST | `/api/v1/task-jobs/check` | 미리 보기의 판정. 본문은 `JobSpec` 배열(50개까지), 답은 단계마다 `{step, refused, needs_confirm, code, reason, details}`(`details`는 거부의 사실들, 예: `SERVER_AGENT_SKIPPED`의 `agent`·`why`) |
| GET | `/api/v1/task-jobs/:id?skip=` | 잡의 상태와 `skip` 바이트부터의 출력(위 출력 라우트와 같은 모양) |
| POST | `/api/v1/task-jobs/:id/cancel` | `{ "force": true }`일 때만 돌고 있는 잡을 취소. 끝난 잡은 그대로 답함 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `TASK_JOB_CLUSTER_ONLY` | 403 | 노드 간 서명이 없음, 또는 매니저가 `?node=` 중계를 거부 |
| `INVALID_REQUEST` | 400 | 잡 ID 형식, ID와 실행·단계 불일치, 단계 번호, 작업 이름 없음, 이 노드가 돌리지 않는 종류, 종류와 설정 불일치, `skip`, 판정 요청의 단계 50개 초과 |
| `TASK_NODE_BUSY` | 409 | 다른 잡이 노드를 잡고 있음 (`details.job_id`, `run_id`, `task`) |
| `TASK_REBOOT_PVE_HOST` | 409 | Proxmox VE 호스트에 보낸 재부팅 단계. 기록하기 전에 거부(필요 여부와 상관없이) |
| `TASK_REBOOT_UNSUPPORTED` | 409 | 재부팅을 예약해야 하는데 systemd가 없음 |
| `SERVER_AGENT_SKIPPED` | 409 | 이 노드가 그 에이전트를 건드리지 않음 (`details.agent`, `why`, 경우에 따라 `installed`·`version`·`os` — 아래 "서버 에이전트 API"의 오류 코드). 기록하기 전에 거부 |
| `TASK_JOB_NOT_FOUND` | 404 | 그런 잡이 없음(시작된 적 없거나 정리됨) |
| `TASK_JOB_RUNNING` | 409 | `force` 없이 돌고 있는 잡을 취소 |
| `DB_ERROR` | 500 | 잡 기록을 읽거나 쓰지 못함 |
| `INTERNAL_ERROR` | 500 | 잡 로그 파일을 만들지 못함 |

---

### 그룹 작업 오류 코드

| 코드 | HTTP 상태 | details | 의미 |
|------|-----------|---------|------|
| `TASK_INVALID` | 400 | — | 작업 문서에 문제가 있음. 저장·수정의 문제 목록은 `data.problems` |
| `TASK_TOO_LARGE` | 400 | `max_kib`, 입력값이면 `input` | 문서가 64 KiB 초과(`max_kib`: `"64"`), 입력값 하나가 16 KiB 초과(`input`: 그 이름, `max_kib`: `"16"`), 입력값 합계가 64 KiB 초과(`input`: `"*"`, `max_kib`: `"64"`) |
| `TASK_NAME_TAKEN` | 409 | — | 다른 작업(저장된 것이나 내장)이 같은 이름 |
| `TASK_NOT_FOUND` | 404 | — | 그런 작업이 없음 |
| `TASK_READ_ONLY` | 409 | — | 내장 작업의 수정·삭제, Git에서 가져온 작업의 수정 |
| `TASK_RUN_NOT_FOUND` | 404 | — | 그런 실행이 없음 |
| `TASK_MANAGERS_NOT_READY` | 409 | `managers` | 모든 매니저가 `tasks-v1`을 알리기를 기다림 |
| `TASK_INPUT_MISSING` | 400 | `input` | 필수 입력에 값도 기본값도 없음 |
| `TASK_NO_TARGETS` | 400 | — | 실행이 돌릴 노드가 없음 |
| `TASK_TOO_MANY_TARGETS` | 400 | `max` | 대상이 200대 초과 |
| `TASK_TARGET_BUSY` | 409 | `node_id`, `run_id` | 진행 중인 다른 실행이 그 노드를 잡고 있음 |
| `TASK_CLUSTER_CHANGING` | 409 | `what` | 전환(`conversion`)이나 승격(`promotion`)이 진행 중이라 실행을 시작하지 않음 |
| `TASK_RUN_ACTIVE` | 409 | `run_id` | 그룹 작업 실행이 진행 중: 클러스터 업데이트·CA 교체·전환·승격을 시작하지 않음, 또는 진행 중인 실행을 다시 실행하려 함 |
| `TASK_JOB_CLUSTER_ONLY` | 403 | — | 노드의 작업 잡 라우트에 서명 없는 요청이나 `?node=` 중계 |
| `TASK_NODE_BUSY` | 409 | `job_id`, `run_id`, `task` | 노드가 다른 잡을 돌리는 중. 실행은 그 노드를 실패로 기록하고 이유에 그 잡을 적음 |
| `TASK_JOB_NOT_FOUND` | 404 | — | 노드에 그 잡이 없음. 실행은 그 단계를 결과 모름(`unknown`)으로 기록하고 다시 시작하지 않음 |
| `TASK_JOB_RUNNING` | 409 | — | 돌고 있는 잡을 `force` 없이 취소 |
| `TASK_REBOOT_PVE_HOST` | 409 | — | Proxmox VE 호스트의 재부팅 거부. 실행은 그 단계를 건너뜀(`Proxmox host`, `code`: 이 코드)으로 기록하고 다음 단계로 감 |
| `TASK_REBOOT_UNSUPPORTED` | 409 | — | systemd가 없는 노드라 재부팅을 예약하지 못함. 그 단계는 실패 |
| `SERVER_AGENT_NOT_CONFIGURED` | 400 | `agent` | `agent` 단계가 있는 작업의 미리 보기·시작인데 그 에이전트의 연결값이 저장되지 않음 |
| `SERVER_AGENT_SKIPPED` | 409 | `agent`, `why`, 경우에 따라 `installed`·`version`·`os` | 노드가 그 에이전트를 건드리지 않음. 실행은 그 단계를 건너뜀(`summary`: 노드의 문장, `code`·`details`: 이 코드와 details)으로 기록하고 다음 단계로 감 |

---

## 에이전트 설치 API (`/api/v1/cluster/agent-installs`)

리더가 SSH로 서버에 접속해 SFPanel 에이전트를 설치하고 클러스터에 등록합니다. 매니저 전용 `/cluster` 그룹에 있으며 에이전트에는 없습니다. 설치의 세션(행의 상태, 인증 정보, 1회용 가입 토큰)은 설치를 시작한 리더의 메모리에만 있으므로 여기의 라우트는 모두 리더가 처리하고, 다른 매니저에서 요청하면 리더로 전달됩니다(본문은 매니저 사이 gRPC를 메모리로만 지나감). 설치의 기록은 그룹 작업의 실행 기록(`kind: "agent-install"`)이라 진행·기록·국면 출력·중지는 실행 라우트를 그대로 씁니다(아래 "실행 라우트로 보는 설치"). 화면은 클러스터 그룹 작업 탭의 내장 작업 `builtin/agent-install`이고, CLI는 없습니다. 리더에서 그 서버로 SSH가 닿지 않으면 기존의 에이전트 토큰(`POST /cluster/token`, `kind: agent`)과 가입 명령을 쓰세요.

- **인증 필요**: 예 (모두)
- 클러스터가 아니면 `400 INVALID_REQUEST`(`Cluster not configured`)
- 막 뽑힌 리더는 이전 리더의 기록을 모두 적용할 때까지 `503 INTERNAL_ERROR`(`The cluster leader is catching up: retry in a few seconds`). 다른 매니저에서 전달된 요청이 도착하기 전에 리더가 바뀌면 시작은 `503 INTERNAL_ERROR`(`This node is not the cluster leader: retry in a few seconds`), 행에 답하는 라우트는 그 노드에 세션이 없으므로 `404 AGENT_INSTALL_NOT_FOUND`
- 모든 라우트는 본문이 1 MiB를 넘으면 핸들러 전에 `413`(Echo의 `{"message":"Request Entity Too Large"}`, 응답 봉투가 아님)
- 시작은 실행을 기록하고 바로 답하므로 전달의 기본 30초 안에 끝납니다. 서버 작업은 요청·브라우저와 떨어져 리더에서 돕니다
- **`401`로 답하지 않습니다.** 서버가 SSH 로그인을 거부하면 그 행의 이유(`AGENT_INSTALL_AUTH_FAILED`)가 될 뿐 HTTP 응답이 아닙니다 — 브라우저는 `401`을 자기 세션 만료로 읽고 로그아웃합니다
- **비밀은 돌려주지 않고, 저장된 로그인 말고는 저장하지도 않습니다.** SSH 비밀번호·개인 키·키 암호문·sudo 비밀번호는 시작 요청의 본문에 실려 오거나, 운영자가 저장해 둔 로그인(아래 "저장된 로그인")에서 리더가 읽습니다. 리더는 그 설치만의 사본을 메모리에 바이트로만 들고 있다가 0으로 덮어 지웁니다. 실행 기록(모든 매니저에 복제됨)·감사 로그·패널 로그·어떤 응답·오류 문장에도 넣지 않고, 대상 서버의 명령 인자에도 넣지 않습니다: sudo 비밀번호는 `sudo -S`의 표준 입력으로, 가입 토큰은 SSH 표준 입력으로 쓴 0600 임시 파일(`install.sh --token-file`)로 넘기고 끝나면 지웁니다. 가입 토큰은 행의 IP에만 묶인 1회용이며(30분) 행이 끝나면 그 토큰을 만든 리더의 토큰 저장소에서 회수됩니다(그사이 리더 자리를 잃었어도). 리더가 재시작했으면 30분 안에 만료됩니다. 감사 로그와 요청 로그에는 메서드와 경로만 남습니다
- **인증 정보는 쓸 일이 없어지면 지웁니다**: 모든 행이 성공하면 끝나자마자, 등록된 행이 실패했으면 [다시 확인]·[되돌리기]를 위해 끝난 뒤 10분(`run.credentials_until`)까지 또는 그 행들을 모두 되돌릴 때까지, 중지하면 바로. 리더가 바뀌면 옛 리더의 메모리와 함께 사라지고, 새 리더는 끝난 설치의 `credentials_until`을 지웁니다
- **한 번에 하나**: 설치가 진행 중이면 다른 설치, 그룹 작업 실행의 시작·다시 실행, 수동 리더 이전(`POST /cluster/leader-transfer`)이 `409 AGENT_INSTALL_ACTIVE`이고, 리더는 선호 리더로 옮기지 않고 자리를 지킵니다. 설치는 진행 중인 실행으로 보이므로 클러스터 업데이트·CA 교체·전환·승격은 `409 TASK_RUN_ACTIVE`로 기다립니다

### POST /api/v1/cluster/agent-installs
설치를 시작합니다(리더). 본문을 검사하고, 시작 판정과 기록은 그룹 작업 실행과 같은 관문 하나 아래에서 이루어집니다. 기록한 뒤 `202`로 답하고 서버는 동시에 `concurrency`대씩 작업합니다. 설치하는 버전은 리더의 버전이고, 모든 매니저가 같은 버전이어야 합니다.

**Request Body:**
```json
{
  "servers": [
    { "host": "192.0.2.21", "port": 22, "name": "web-1", "group": "web" },
    { "host": "peer-node.<tailnet>.ts.net" }
  ],
  "account": {
    "user": "ops",
    "method": "password",
    "password": "…",
    "sudo_same": true
  },
  "review": false,
  "mode": "auto",
  "concurrency": 3
}
```

| 필드 | 설명 |
|------|------|
| `servers` | 1~50대. 입력 순서대로 행 `s1`, `s2` …가 됨 |
| `servers[].host` | IP 또는 호스트 이름(Tailscale MagicDNS 이름 포함, 리더가 IPv4를 먼저 골라 풂). 같은 서버를 두 번 넣을 수 없음(IP는 정규형으로, 이름은 대소문자와 끝의 `.`을 무시하고 비교) |
| `servers[].port` | SSH 포트 1~65535. 생략하면 22 |
| `servers[].name` | 노드 이름(1~63자, 영문·숫자·`.`·`-`·`_`, 영문·숫자로 시작). 생략하면 서버의 hostname — 노드 이름이 될 수 없으면 그 행이 `AGENT_INSTALL_NAME_INVALID`로 멈춤. 등록 뒤에는 바꿀 수 없음 |
| `servers[].group` | 연결 확인 뒤 노드의 기존 라벨에 합쳐 붙일 `group` 라벨(영문·숫자·`.`·`_`·`-`, 63자까지) |
| `account.user` | 모든 서버에 같이 쓰는 SSH 사용자. `root`면 sudo가 필요 없음 |
| `account.method` | `password` · `key` · `tailscale`(Tailscale SSH: SSH `none` 인증으로 붙고, tailnet 규칙이 `check`면 행이 `awaiting: "check"`로 확인 주소를 보여 주며 10분까지 기다림) |
| `account.password` | `password` 방식의 접속 비밀번호. 그 방식에만, 필수 |
| `account.key` | `key` 방식의 개인 키(OpenSSH·PEM). 그 방식에만, 필수 |
| `account.passphrase` | 개인 키의 암호문. `key` 방식에만, 선택 |
| `account.sudo_password` | root가 아닌 로그인의 sudo 비밀번호. 없으면 비밀번호 없는 sudo(`sudo -n`)만 됨 |
| `account.sudo_same` | sudo 비밀번호가 접속 비밀번호와 같음. `password` 방식에만, `sudo_password`와 함께 쓸 수 없음 |
| `account.login` | 저장된 로그인의 `id`(아래 "저장된 로그인"). 이것만 넣으면 그 로그인이 계정이 됨 — 계정의 다른 필드는 모두 비우거나 `false`. 리더가 시작할 때 읽어 이 설치만의 사본을 만들고(전달한 매니저는 읽지 않음), 실행 기록에는 그 이름만 남김(`run.inputs.login`). 저장된 로그인이 서버에 비밀을 보내면 사설 주소나 리더의 tailnet 주소인 서버로만 감 — 그 밖의 서버는 행 이유 `AGENT_INSTALL_LOGIN_OFF_NETWORK` |
| `review` | `true`면 모든 서버가 호스트 키 승인과 사전 점검까지만 하고 `awaiting: "review"`에서 멈춤. `POST …/proceed` 한 번으로 통과한 서버만 설치 |
| `mode` | `auto`(기본: 사전 점검에서 서버가 `https://github.com`에 닿으면 온라인) · `online`(서버가 그 버전의 릴리스 아카이브를 GitHub에서 받아 리더가 서명 확인한 `checksums.txt`로 확인) · `offline`(리더가 서버 CPU의 아카이브를 받아 서명 확인 뒤 SSH로 올림) |
| `concurrency` | 동시에 작업할 서버 수 1~5. 생략하면 3 |

없는 필드(예: 철자가 틀린 `sudo_pasword`)가 있으면 조용히 버리지 않고 거부합니다.

**Response (202):** `{ "success": true, "data": { "run_id": "20261102-091500-3fa2c1" } }`

진행은 `GET /cluster/task-runs/:id/stream`으로 봅니다. 각 행은 다섯 국면을 지납니다: 0 접속(호스트 키를 잡아 `awaiting: "host_key"`로 멈추고, 승인 전에는 아무 명령도 보내지 않음) → 1 사전 점검(OS·CPU·systemd·root/sudo·포트·시계·리더의 클러스터 포트에 닿는지·입력한 IP·기존 SFPanel·디스크, 그리고 클러스터의 등록 관문. 단독 패널이 있으면 `awaiting: "standalone"`) → 2 설치(`systemd-run` 아래 리더 바이너리에 든 `install.sh`) → 3 등록(묶은 IP로 새 에이전트를 찾음) → 4 연결 확인(리더의 하트비트로 온라인이고 같은 버전, 리더가 클러스터 포트로 중계한 `GET /api/v1/health` 200, 패널 포트의 HTTPS `GET /api/v1/health` 200 — 3초마다 3분까지. 그다음 `group` 라벨). 운영자를 기다리는 질문은 30분 안에 답이 없으면 그 행이 `AGENT_INSTALL_FAILED`(`no_answer`)로 끝납니다. 등록 전에 실패하면 그 행이 서버에 남긴 것(임시 디렉터리, 이번 실행이 설치를 시작했고 원래 SFPanel이 없었으면 SFPanel 자체)을 같은 SSH로 지웁니다.

감사 로그에는 요청 행(`POST /api/v1/cluster/agent-installs`, 본문 없음)과 함께, 리더가 실행 ID를 붙인 시작(`POST /api/v1/cluster/agent-installs/<run_id>#start`, 202)과 끝(`TASK /api/v1/cluster/task-runs/<run_id>#end:<status>`), 되돌리기(`POST /api/v1/cluster/task-runs/<run_id>#revert:<행>`)를 시작한 운영자 이름으로 남깁니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `AGENT_INSTALL_INVALID` | 400 | 설치 요청이 아님. `details.field`가 무엇이 잘못됐는지를 본문의 이름으로 말함: `body`(JSON이 아니거나 없는 필드), `servers`(0대 또는 50대 초과, `details.max`: `"50"`), `user`, `method`, `password`·`key`·`passphrase`(방식에 필요한 비밀이 없거나 다른 방식의 비밀이 있음 — Tailscale SSH는 비밀을 받지 않음), `sudo_same`, `sudo_password`, `login`(저장된 로그인과 다른 계정 필드를 함께 보냄), `mode`, `concurrency`, 그리고 한 서버의 것이면 `details.row`(`s1` …)와 `host`·`port`·`name`·`group`. 같은 서버를 두 번 넣었으면 `field: host`와 `details.same_as`(먼저 나온 행) |
| `AGENT_INSTALL_LOGIN_NOT_FOUND` | 404 | `account.login`이 클러스터에 없는 로그인 |
| `AGENT_INSTALL_ACTIVE` | 409 | 다른 설치가 진행 중 (`details.run_id`) |
| `TASK_RUN_ACTIVE` | 409 | 그룹 작업 실행이 진행 중 (`details.run_id`) |
| `AGENT_INSTALL_MIXED_VERSIONS` | 409 | 매니저들의 버전이 다름: 설치는 리더의 버전으로 고정하므로 클러스터를 먼저 업데이트 (`details.version`: 리더의 버전, `details.managers`: `이름 (버전), …`). 아직 하트비트가 없는 매니저는 셈하지 않음 |
| `AGENT_INSTALL_UNRELEASED` | 409 | 리더의 버전이 릴리스(`X.Y.Z`)가 아닌데, 환경 변수 `SFPANEL_AGENT_ARCHIVES`가 그 버전의 아카이브와 `checksums.txt`가 든 디렉터리를 가리키지 않음 (`details.version`). 릴리스 빌드는 이 변수를 읽지 않음 |
| `UPDATE_IN_PROGRESS` · `CLUSTER_CA_ROTATING` · `TASK_CLUSTER_CHANGING` | 409 | `POST /cluster/task-runs`와 같음 |

---

### GET /api/v1/cluster/agent-installs/tailnet
리더의 tailnet에서 설치할 서버를 고르도록, 리더가 `tailscale status --json`(10초 제한)을 읽어 그 Linux 기기들을 답합니다. 서버에 닿는 것은 리더이므로 리더가 읽고, 다른 매니저는 전달합니다. 아무것도 쓰지 않고, 서버에 아무것도 보내지 않습니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "on_tailscale": true,
    "reason": "",
    "peers": [
      { "name": "web-01", "dns_name": "web-01.example.ts.net", "ip": "100.64.0.31",
        "os": "linux", "online": true, "ssh": true, "node": "" }
    ]
  }
}
```

| 필드 | 설명 |
|------|------|
| `on_tailscale` | 리더가 tailnet에 있는지. `false`면 `peers`는 빈 배열 |
| `reason` | `on_tailscale: false`인 까닭: `not_installed`(`tailscale` 명령이 없음) · `not_running`(`BackendState`가 `Running`이 아니거나 `tailscale`이 tailscaled에 연결하지 못함) · `no_address`(리더 자신에게 IPv4 Tailscale 주소가 없음). 그 밖에는 `""` |
| `peers[].name` | 기기의 호스트 이름(`HostName`) |
| `peers[].dns_name` | MagicDNS 이름, 끝의 `.` 없이 |
| `peers[].ip` | 기기의 IPv4 Tailscale 주소. 없는 기기는 목록에 없음 |
| `peers[].os` | 언제나 `linux`: 설치는 다른 OS를 지원하지 않으므로 그 밖의 기기는 목록에 없음 |
| `peers[].online` | Tailscale이 보는 온라인 여부. 온라인인 기기가 먼저, 그다음 이름순 |
| `peers[].ssh` | Tailscale이 그 기기의 SSH 호스트 키를 알려 주는지(`sshHostKeys`가 비어 있지 않음). Tailscale SSH를 켠 기기가 그렇게 알려 줌 |
| `peers[].node` | 그 주소를 가진 클러스터 노드(매니저나 에이전트)의 이름, 없으면 `""` |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `AGENT_INSTALL_TAILNET_FAILED` | 500 | `tailscale status --json`이 실패했거나 읽을 수 있는 상태를 내놓지 않음. `message`는 명령의 출력을 정리(`SanitizeOutput`)한 것. 리더가 tailnet에 없는 것은 실패가 아니라 위의 `reason` |

---

### 저장된 로그인 (`/api/v1/cluster/agent-installs/logins`)
설치 창이 고르는, 이름을 붙여 저장한 SSH 로그인입니다. 설치할 서버들이 같은 초기 계정을 쓸 때 계정을 매번 입력하지 않도록 클러스터가 보관합니다. 네 라우트 모두 리더가 처리하고(다른 매니저는 본문 그대로 전달) 리더의 복제 상태로 답하므로, 저장한 직후의 목록에 바로 보입니다. 클러스터가 아니면 `400`, 막 뽑힌 리더는 `503`인 것은 위와 같습니다. POST·PUT의 본문은 64 KiB까지입니다(넘으면 `413`): 로그인은 모든 매니저에 복제돼 32개까지 남으므로 시작 본문의 1 MiB보다 작게 잡았고, 가장 큰 개인 키도 넉넉히 들어갑니다. 감사 로그와 요청 로그에는 메서드와 경로만 남습니다.

- **보관 위치**: 복제 설정 맵의 `installlogin/<id>`(JSON). 비밀(비밀번호·개인 키·키 암호문·sudo 비밀번호)은 `jwt_secret`·클러스터 CA 키처럼 평문으로, 모든 매니저의 Raft 로그와 스냅숏(`/var/lib/sfpanel/cluster`, root만 읽음)에 남습니다. 에이전트는 Raft가 없으므로 갖지 않습니다. 운영자가 저장을 고른 예외이며, 그 밖의 규칙(실행 기록·감사 로그·패널 로그·응답·오류 문장·명령 인자에 비밀 없음)은 그대로입니다
- **쓰기 전용**: 어떤 응답도 저장된 비밀을 돌려주지 않습니다. 비밀 대신 `has_password`·`has_key`·`has_passphrase`·`has_sudo_password`로 있는지만 답합니다
- 클러스터마다 32개까지. 이름은 앞뒤 공백을 뺀 1~64자에 제어 문자가 없고, 대소문자를 무시하고 겹치지 않음
- 설치는 시작할 때 로그인을 읽어 자기 사본을 만듭니다. 그 뒤에 로그인을 바꾸거나 지워도 진행 중인 설치는 그 사본으로 끝까지 갑니다

**로그인 뷰** — 네 라우트가 로그인을 답하는 유일한 모양:
```json
{ "id": "3f9a1c0b7d2e4a61", "name": "기본 계정", "user": "ubuntu", "method": "password",
  "has_password": true, "has_key": false, "has_passphrase": false,
  "sudo_same": true, "has_sudo_password": false,
  "created_at": "2026-11-03T09:00:00Z", "updated_at": "2026-11-03T09:00:00Z", "updated_by": "admin" }
```

| 필드 | 설명 |
|------|------|
| `id` | 리더가 만든 16자리 16진수 |
| `name` | 앞뒤 공백을 뺀 이름 |
| `method` | `password` · `key` · `tailscale`(시작 본문의 `account.method`와 같은 이름) |
| `has_password`, `has_key`, `has_passphrase`, `has_sudo_password` | 그 비밀이 저장돼 있는지 |
| `sudo_same` | sudo 비밀번호가 접속 비밀번호와 같음 |
| `created_at`, `updated_at` | 처음 저장한 시각, 마지막으로 저장한 시각 |
| `updated_by` | 마지막으로 저장한 세션의 사용자 |

| 메서드 | 경로 | 본문 | 응답 |
|--------|------|------|------|
| GET | `/api/v1/cluster/agent-installs/logins` | 없음 | `200 { "logins": [뷰, …] }`, 이름순(대소문자 무시). 없으면 `[]` |
| POST | `/api/v1/cluster/agent-installs/logins` | 아래 | `201 { "login": 뷰 }` |
| PUT | `/api/v1/cluster/agent-installs/logins/:id` | 아래 | `200 { "login": 뷰 }` |
| DELETE | `/api/v1/cluster/agent-installs/logins/:id` | 없음 | `200 { "id": "…" }` (작업 삭제와 같은 모양) |

**Request Body (POST, PUT):**
```json
{ "name": "기본 계정", "user": "ubuntu", "method": "password",
  "password": "…", "key": "", "passphrase": "", "sudo_same": true, "sudo_password": "" }
```

`name` 말고는 시작 본문의 `account`와 같은 필드, 같은 규칙입니다(방식마다 받는 비밀이 정해져 있고, `sudo_same`은 `password` 방식에만). 없는 필드는 거부합니다.

**PUT은 저장된 것과 합칩니다.** 비워 둔 비밀은 새 방식이 그 비밀을 쓰면 저장된 것을 그대로 둡니다. 새 개인 키를 보내면 암호문은 본문의 것으로 바뀝니다(비우면 암호문 없음). 키를 비워 두면 저장된 키와 함께 저장된 암호문도 남습니다(본문에 암호문이 있으면 그것으로 바뀜). `sudo_same: true`면 저장된 sudo 비밀번호를 지웁니다. 새 방식이 쓰지 않는 저장된 비밀은 지워집니다 — 예를 들어 `password`에서 `key`로 바꾸면 비밀번호가 사라지고, 다시 `password`로 바꿀 때는 비밀번호를 보내야 합니다. 합친 결과를 시작과 같은 규칙으로 검사합니다. `key`·`tailscale` 방식에서 저장된 sudo 비밀번호를 비밀번호 없는 sudo로 되돌리는 방법은 없습니다(비우면 남음): 로그인을 지우고 다시 저장합니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `AGENT_INSTALL_INVALID` | 400 | `details.field`: `body`(JSON이 아니거나 없는 필드), `name`(앞뒤 공백을 뺀 1~64자가 아니거나 제어 문자가 있음, `details.max`: `"64"`), `user`, `method`, `password`·`key`·`passphrase`, `sudo_same`, `sudo_password`(시작의 계정과 같은 규칙. PUT은 합친 결과로) |
| `AGENT_INSTALL_LOGIN_NOT_FOUND` | 404 | PUT·DELETE의 `:id`가 없는 로그인 |
| `AGENT_INSTALL_LOGIN_EXISTS` | 409 | 다른 로그인이 같은 이름(대소문자 무시)을 씀 (`details.field`: `name`) |
| `AGENT_INSTALL_LOGIN_LIMIT` | 409 | 이미 32개를 저장함 (`details.max`: `"32"`) |

---

### 행의 질문에 답하기
리더가 처리합니다(다른 매니저는 전달). `:id`는 실행 ID, `:key`는 행 키(`s1` …). 성공하면 `200 { "success": true, "data": null }`이고, 그 결과는 실행 기록과 스트림으로 봅니다.

| 메서드 | 경로 | 본문 | 설명 |
|--------|------|------|------|
| POST | `/api/v1/cluster/agent-installs/:id/servers/:key/host-key` | `{ "fingerprint": "ED25519 SHA256:…", "accept": true }` | 호스트 키 승인. `fingerprint`는 행이 보여 준 `host_key`(또는 그 `SHA256:…` 부분) 그대로. 그 키 하나만 받아 다시 접속하므로 승인과 접속 사이에 키가 바뀌면 그 행이 `AGENT_INSTALL_HOST_KEY_CHANGED`로 실패. `accept: false`면 그 서버만 멈춤(`stopped`, `fingerprint` 불필요) |
| POST | `/api/v1/cluster/agent-installs/:id/servers/:key/standalone` | `{ "accept": true }` | 단독 패널을 에이전트로 바꾸는 것을 확인 — 로컬 로그인이 사라지고 HTTPS로 바뀜. `false`면 그 서버를 건너뜀(`skipped`) |
| POST | `/api/v1/cluster/agent-installs/:id/proceed` | 없음 | `review`로 멈춘 모든 서버를 설치로 보냄 |
| POST | `/api/v1/cluster/agent-installs/:id/servers/:key/recheck` | 없음 | 등록됐지만 연결 확인에 실패한 행의 세 가지 확인을 다시 함. 실행이 다시 `running`이 되어(다른 실행·리더 이전을 막음) 끝나면 다시 끝을 기록. 인증 정보가 필요 없음 |
| POST | `/api/v1/cluster/agent-installs/:id/servers/:key/revert` | 없음 | 등록된 채 실패했거나 중지된 행을 되돌림: 노드를 클러스터에서 제거하고, 원래 SFPanel이 없던 서버면 인증 정보가 남아 있는 동안 SSH로 `install.sh uninstall --purge`와 이번 실행이 만든 빈 `/opt/stacks`를 지움(뒤에서 진행: `reason_details.reverted`가 `removing` → `purged` · `cleanup_failed`). 원래 SFPanel이 있던 서버(`sfpanel_before`: 바이너리나 남은 데이터)는 인증 정보와 상관없이 노드 제거만 하고 행의 이유를 그대로 둠(`reverted: removed`, `standalone: "1"`) — 그 로컬 계정은 이미 사라졌고 데이터는 운영자의 것이므로 손대지 않음. 그 밖의 행은 인증 정보가 이미 지워졌으면(중지한 뒤에는 늘) 노드만 제거하고 행의 이유가 `AGENT_INSTALL_CREDENTIALS_GONE`(`reverted: removed`)이 되며, 서버의 정리는 운영자 몫 |

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `AGENT_INSTALL_INVALID` | 400 | 읽을 수 없는 본문이나 없는 필드(`field: body`), `accept`가 없음(`field: accept`), 승인인데 `fingerprint`가 없음(`field: fingerprint`) |
| `AGENT_INSTALL_NOT_FOUND` | 404 | 이 리더에 그 실행의 세션이 없음(리더가 바뀌었거나, 그 뒤 다른 설치가 시작됨), 또는 그 실행에 그런 행이 없음 |
| `AGENT_INSTALL_NOT_WAITING` | 409 | 그 행이 그 질문을 하고 있지 않음, `review`로 멈춘 행이 없음, 다시 확인·되돌리기할 행이 아님(다시 확인은 등록된 채 실패한 행만 — 설치를 중지한 뒤에는 안 됨, 되돌리기는 등록된 채 실패했거나 중지된 행만, 되돌린 행은 다시 안 됨) |
| `AGENT_INSTALL_HOST_KEY_CHANGED` | 409 | 승인한 지문이 행이 보여 준 것과 다름. 행은 계속 기다림 (`details.host_key`: 행이 보여 준 것) |

---

### 실행 라우트로 보는 설치
설치는 실행 기록이므로 `GET /cluster/task-runs`, `GET /cluster/task-runs/:id`, `GET /cluster/task-runs/:id/stream`이 작업 실행과 같이 답합니다(어느 매니저든 복제 상태에서). 실행 기록에는 계정도 비밀도 없습니다.

| 필드 | 설명 |
|------|------|
| `run.kind` | `"agent-install"`. 작업 실행에는 없음 |
| `run.task_id`, `run.task_name` | `builtin/agent-install`, `에이전트 설치 (SSH)`(화면은 i18n으로 이름을 붙임) |
| `run.inputs` | `{ "mode", "review", "version" }`만, 저장된 로그인으로 시작했으면 그 이름인 `login`도 — `version`은 설치하는 버전. 계정과 비밀은 없음 |
| `run.nodes`, `run.waves` | 행 키(`s1` …). 노드 ID가 아님 |
| `run.batch` | `concurrency` |
| `run.status` | `running` → `succeeded`(실패한 행이 없음) · `failed`(실패한 행이 있음) · `stopped`(중지). 리더가 바뀌면 새 리더가 진행 중인 설치를 이어받지 않고 `failed`, `reason: "AGENT_INSTALL_LEADER_CHANGED"`로 끝냄(등록 안 된 행과 진행 중이던 행은 그 이유로 실패, 등록된 행은 `node_id`를 지님) |
| `run.credentials_until` | 인증 정보를 지울 시각. 등록된 행이 실패해 인증 정보를 남겨 둔 동안만 있음 |
| `nodes.<행>.status` | `pending`, `running`, `succeeded`, `failed`, `skipped`(단독 패널 전환을 거절), `stopped`(호스트 키를 거절했거나 설치를 중지) |
| `nodes.<행>.host` | 입력 그대로 |
| `nodes.<행>.ip` | 리더가 푼 주소: 에이전트의 advertise 주소이자 토큰을 묶은 주소 |
| `nodes.<행>.name`, `group` | 입력 그대로(이름을 비웠으면 없음) |
| `nodes.<행>.node_id` | 등록된 에이전트의 노드 ID: 행의 IP에 있는 매니저가 아닌 노드(사전 점검은 그 IP의 노드를 거부하므로 그 뒤에 나타난 노드는 이 행의 install.sh가 등록한 것). install.sh가 등록한 뒤 실패하거나 시간을 넘겼거나, 그 뒤 중지된 행도 지님 |
| `nodes.<행>.sfpanel_before` | 사전 점검을 통과할 때 서버에 SFPanel이 있었는지(바이너리, 또는 `install.sh uninstall`이 남기는 `/etc/sfpanel`·`/var/lib/sfpanel`·`/var/log/sfpanel`). 그런 서버는 지우지 않음 |
| `nodes.<행>.awaiting` | 운영자를 기다리는 질문: `host_key`, `check`, `standalone`, `review` |
| `nodes.<행>.host_key` | 첫 접속에서 잡은 호스트 키, `"ED25519 SHA256:…"`. 승인 뒤에도 남음 |
| `nodes.<행>.host_key_tailscale` | Tailscale 주소의 서버일 때, `host_key`를 Tailscale이 그 주소의 기기에 대해 알려 주는 같은 종류의 호스트 키와 견준 결과: `match`(같은 키가 있음) · `mismatch`(그 종류의 키가 있지만 모두 다름). Tailscale 주소가 아니거나, 그 기기가 tailnet에 없거나, 그 종류의 키가 없거나, 리더가 tailnet을 읽지 못했으면 없음(못 읽은 것은 접속 국면의 출력에 한 번 남김). `host_key`와 같은 기록에 실리므로 질문과 함께 보임. 표시일 뿐이라 승인은 여전히 운영자가 함 |
| `nodes.<행>.check_url` | `awaiting: "check"`인 동안 Tailscale SSH의 확인 주소. 화면은 `https:` 주소만 링크하고 호스트를 보여 줌 |
| `nodes.<행>.reason`, `reason_details` | 실패 이유 코드와 화면이 문장을 만드는 값(아래 "행 이유 코드"). 되돌린 행은 `reason`을 그대로 두고 `reason_details.reverted`를 더함 |
| `nodes.<행>.steps` | 언제나 다섯 국면(0 접속 · 1 사전 점검 · 2 설치 · 3 등록 · 4 연결 확인). 이름은 보내지 않음. `job_id`: `install/<행>/<국면>`. `changed`는 성공한 설치 국면(서버에 SFPanel을 두고 가입시킴)에만 `true` |

`GET /cluster/task-runs/:id`의 최상위 `steps`는 설치에는 없습니다.

- **국면 출력** `GET /cluster/task-runs/:id/nodes/<행>/steps/<국면>/output?skip=`: 리더가 자기 세션의 국면 로그로 답합니다(다른 매니저는 리더로 전달, 막 뽑힌 리더는 `503`). 국면당 1 MiB까지, 로그처럼 걸러짐(`SanitizeLogPiece`). `kind: "agent-install"`이고 `exit_code`·`summary`는 없습니다. 그 실행의 세션이 리더에 없으면(리더가 바뀌었거나 다른 설치가 시작됨) `404 AGENT_INSTALL_LOG_GONE`
- **중지** `POST /cluster/task-runs/:id/stop`: 진행 중인 행을 멈추고 토큰을 회수하고, 인증 정보를 바로 지웁니다. 에이전트가 등록된 행은 노드를 지닌 채 `stopped`, `AGENT_INSTALL_STOPPED`로 끝나고(설치 중이었으면 가입을 지난 설치 유닛은 끝나도록 둠) [되돌리기]로만 노드가 빠집니다. 등록되지 않은 행은 설치 유닛을 멈추고(`systemctl stop`) 서버를 정리합니다. 끝난 설치면 남겨 둔 인증 정보만 지웁니다. `force`는 무시합니다. 세션이 없는 진행 중 설치(리더가 바뀜)는 그 자리에서 리더 변경과 같이 끝냅니다
- **다시 실행** `POST /cluster/task-runs/:id/rerun`: `409 AGENT_INSTALL_NOT_RERUNNABLE` — 인증 정보가 남아 있지 않으므로 설치 창에서 새로 시작합니다
- 작업 라우트에서 `builtin/agent-install`은 목록과 조회(`GET /cluster/tasks/:id`)에만 나오고, 미리 보기·실행 시작은 `404 TASK_NOT_FOUND`, 수정·삭제는 `409 TASK_READ_ONLY`

---

### 행 이유 코드

행(`nodes.<행>.reason`)이 끝난 이유입니다. HTTP 응답의 코드가 아니며, 화면이 `reason_details`로 문장을 만듭니다. `reason_details`의 값은 대상 서버가 정한 것(`os-release`, 명령의 오류 등)일 수 있어, 각 값을 256바이트까지(UTF-8 문자 경계에서) 자릅니다.

| 코드 | `reason_details` | 의미 |
|------|------------------|------|
| `AGENT_INSTALL_UNREACHABLE` | `host` 또는 `address`, `tailscale`, `managers` | 이름이 주소로 풀리지 않음(`host`), 또는 리더에서 SSH가 닿지 않음(`address`). Tailscale 주소의 서버인데 리더에 Tailscale 주소가 없으면 `tailscale: "leader_none"`과 Tailscale 주소가 있는 매니저 이름(`managers`, 쉼표로 구분, 없으면 빈 값) — 리더십을 그 매니저로 옮기라는 뜻 |
| `AGENT_INSTALL_AUTH_FAILED` | — | 서버가 SSH 로그인을 거부함 |
| `AGENT_INSTALL_HOST_KEY_CHANGED` | `host_key`, `approved` | 승인한 것과 다른 호스트 키를 내놓음(가운데 사람 공격일 수 있음). `host_key`: 서버가 내놓은 키(승인한 키 종류의 키를 내놓지 않았으면 없음), `approved`: 승인한 키 |
| `AGENT_INSTALL_NOT_ROOT` | `sudo` | root가 될 수 없음: `none`(sudo 없음), `password`(sudo가 비밀번호를 묻는데 받지 않음), `refused`(sudo가 받은 비밀번호를 거부) |
| `AGENT_INSTALL_OS` | `os_id`, `os_like` | Ubuntu·Debian이 아님 |
| `AGENT_INSTALL_ARCH` | `arch` | 릴리스가 없는 CPU(amd64·arm64만) |
| `AGENT_INSTALL_NO_SYSTEMD` | — | systemd가 없음 |
| `AGENT_INSTALL_NO_TOOLS` | `missing` | 설치에 필요한 명령이 없음(쉼표로 구분) |
| `AGENT_INSTALL_DISK` | `free_kb`, `need_kb` | 디스크 공간 부족 |
| `AGENT_INSTALL_PORT_BUSY` | `port`, `owner` | 3628·3629를 다른 프로그램이 씀(`owner`: 프로세스 이름, 모르면 `?`) |
| `AGENT_INSTALL_CLOCK` | `skew_seconds` | 시계가 리더와 30초 넘게 다름(매니저가 중계를 거부함) |
| `AGENT_INSTALL_CANNOT_REACH_MANAGER` | `manager` | 서버가 리더의 클러스터 포트(대상의 망에 맞는 주소)에 닿지 않음 |
| `AGENT_INSTALL_IP_NOT_LOCAL` | `ip` | 서버가 그 IP를 갖고 있지 않음 |
| `AGENT_INSTALL_NO_INTERNET` | — | 온라인 설치인데 서버가 GitHub 릴리스에 닿지 않음 |
| `AGENT_INSTALL_ALREADY_AGENT` | — | 이미 에이전트 |
| `AGENT_INSTALL_ALREADY_MANAGER` | — | 클러스터 매니저 |
| `AGENT_INSTALL_MANAGER_FILES` | `files` | 매니저가 두는 파일(CA 키·Raft 상태·가입 토큰)이 남아 있음 |
| `AGENT_INSTALL_OPERATOR_TLS` | `ca_file` | 패널이 운영자 인증서로 HTTPS를 냄(`server.tls.cert_file`·`key_file`). 가입은 패널 인증서가 127.0.0.1과 advertise 주소에 맞아야 하며, install.sh가 패널을 멈춘 뒤에야 거부하므로 미리 거부. `ca_file`: `server.tls.ca_file`이 있으면 `1`, 없으면 `0` |
| `AGENT_INSTALL_NEWER_INSTALLED` | `installed`, `version` | 설치할 버전보다 새것(또는 읽을 수 없는 버전)이 있음 — 내리지 않음 |
| `AGENT_INSTALL_NAME_INVALID` | `name` 또는 `hostname` | 노드 이름이 될 수 없음. 이름을 비웠으면 서버의 hostname — 이름을 넣어 다시 |
| `AGENT_INSTALL_CLUSTER_NOT_READY` | `gate`, `tailscale`, `managers` | 클러스터가 지금 등록을 받지 않음: `proxy_rotation`(프록시 비밀 교체 직후), `ca_rotation`, `managers`(모든 매니저가 에이전트를 지원하지 않음), `max_agents`, `ca_key`, `join_address`(리더에 그 서버의 망 주소가 없어 가입시킬 주소가 없음 — Tailscale 주소의 서버면 `AGENT_INSTALL_UNREACHABLE`처럼 `tailscale`·`managers`), `other` |
| `AGENT_INSTALL_IDENTITY_TAKEN` | `name`, `ip`, `row` | 클러스터의 노드나 같은 설치의 다른 행(`row`)이 이미 그 이름·주소를 가짐 |
| `AGENT_INSTALL_FAILED` | `step`, `exit`, `error`, `timeout_minutes`, `no_answer`, `ip` | 자기 코드가 없는 실패. `step`: `ssh`, `login_check`, `probe`, `checksums`, `archive`, `ca_pin`, `mktemp`, `systemd-run`, `install`(`exit`, 또는 30분이 지나 `timeout_minutes`), `register`(install.sh가 0으로 끝났는데 그 `ip`의 에이전트가 없음). 질문에 30분 안에 답이 없으면 `no_answer`: `host_key` · `standalone` · `review`. 행의 국면 출력에 무슨 일이 있었는지 남음 |
| `AGENT_INSTALL_OFFLINE` | `cause`와 그 값 | 등록됐지만 3분 안에 연결 확인을 통과하지 못함. `cause`: `agent_to_managers`(하트비트가 오지 않음 — 에이전트가 매니저의 `port`에 닿지 않음), `version`(다른 `version`으로 하트비트), `managers_to_agent`(하트비트는 오는데 리더의 호출이 실패 — `failed`: `relay` · `panel` · `relay,panel`, `ports`: 그 노드의 `grpc,api` 포트, 방화벽 확인). [다시 확인]·[되돌리기] |
| `AGENT_INSTALL_LEADER_CHANGED` | — | 설치 도중 리더가 바뀜: 인증 정보와 토큰이 옛 리더에만 있었음. `node_id`가 있으면 에이전트로 등록됨 — 노드 화면에서 확인 |
| `AGENT_INSTALL_CREDENTIALS_GONE` | `reverted` | 인증 정보가 지워진 뒤에 되돌림: 노드는 제거했고 서버의 정리는 운영자 몫, 또는 인증 정보가 사라진 뒤 그 행이 접속하려 함 |
| `AGENT_INSTALL_LABEL_FAILED` | `group` | 성공한 행(`status: "succeeded"`, `node_id` 있음): 에이전트는 연결 확인을 통과했으나 `group` 라벨을 붙이지 못함. 실행은 이 때문에 실패하지 않고 인증 정보도 남기지 않음 — 노드 화면에서 라벨을 붙임 |
| `AGENT_INSTALL_LOGIN_OFF_NETWORK` | `address`, `tailnet` | 저장된 로그인이 서버에 비밀(`password` 방식의 비밀번호, 또는 sudo 비밀번호 — `sudo_same`이면 접속 비밀번호)을 보내는데, 행의 주소(`address`: 행의 IP)가 사설 주소(10/8·172.16/12·192.168/16·fc00::/7)도 아니고 리더의 tailnet이 피어로 올린 Tailscale 주소도 아님. 리더가 tailnet을 읽지 못해도(`tailscale`이 없거나 tailscaled가 응답하지 않거나 `BackendState`가 `Running`이 아님) 거부하고, 접속 국면 출력에 이유를 남김. 행의 주소가 Tailscale 주소면 `tailnet`이 무엇에 막혔는지 말함: `unknown`(리더가 tailnet을 읽지 못했거나 Tailscale이 `Running`이 아님), `not_listed`(읽었는데 그 IP를 가진 피어가 없음). 그 밖의 주소는 `address`만. 호스트 키를 받기 전에 멈추므로 서버에는 아무것도 가지 않음. 저장된 비밀이 매니저들의 망, 곧 사설 주소와 리더의 tailnet(운영자가 설치하는 곳)에만 가게 하는 범위 제한으로, 잘못 친 주소나 공인 주소로 풀리는 이름은 저장된 비밀을 받지 못함. 패널 세션은 막지 못함: 패널은 어느 세션에나 모든 매니저의 root 터미널과 파일 관리자를 주고, 매니저의 Raft 데이터에는 저장된 로그인이 JWT 키처럼 평문으로 있으므로, 패널 세션은 사실상 저장된 로그인이 여는 서버의 관리자임. 창에서 직접 입력한 계정과, sudo 비밀번호가 없는 `key` 방식(공개 키 인증은 키를 보내지 않음)은 제한이 없음 |
| `AGENT_INSTALL_STOPPED` | `registered` | 에이전트가 등록된 뒤 운영자가 설치(또는 다시 확인)를 중지함(`registered: "1"`, `status: "stopped"`, `node_id` 있음). 노드는 되돌릴 때까지 클러스터에 남음. [되돌리기]만 — 다시 확인은 없음 |

어느 행이든 되돌리면 `reason_details.reverted`(`removing` · `purged` · `cleanup_failed` · `removed`)가, 원래 SFPanel이 있던 서버면 `standalone: "1"`이 더해집니다. 원래 SFPanel이 있던 서버에서 설치가 등록 없이 끝나면, 사전 점검 때 돌고 있던 패널을 다시 켜고 `reason_details.panel`(`restarted` · `restart_failed`)을 더합니다.

---

## 서버 에이전트 API (`/api/v1/agents`)

각 서버의 모니터링·보안 에이전트 — Zabbix Agent 2와 Wazuh 에이전트 — 를 보는 API입니다. 상태는 서버마다 자기 것을 읽고, 연결값(Zabbix 서버와 Wazuh 매니저의 주소 등)은 클러스터 전체에 하나입니다. 배포와 연결값 다시 적용은 이 API가 아니라 그룹 작업의 내장 작업 `builtin/zabbix-agent`·`builtin/wazuh-agent`(단계 종류 `agent`, 위의 "그룹 작업 API")가 합니다. 화면은 `모든 서버 › 에이전트`(`/agents`)이고, CLI는 없습니다.

- **인증 필요**: 예 (모두)
- `GET /agents/status`는 매니저와 에이전트 모두에 있습니다. 화면이 서버마다 `?node=<노드 ID>`로 부르고, 그 서버가 자기 에이전트를 읽어 답합니다. 아무것도 바꾸지 않습니다. 이 라우트가 없는 옛 버전의 노드는 `404 NOT_FOUND`
- `GET`·`PUT /agents/settings`는 매니저에만 있습니다. 클러스터가 아니면 `400 INVALID_REQUEST`(`Cluster not configured`). 읽기는 받은 매니저가 자기 복제 상태에서 답하므로 `?node=`는 필요 없습니다. 쓰기는 받은 매니저가 값을 정규화하고 검사한 뒤 리더로 전달하고, 리더가 다시 검사해 저장합니다
- 막 뽑힌 리더는 이전 리더의 기록을 모두 적용할 때까지 쓰기에 `503 INTERNAL_ERROR`(`The cluster leader is catching up: retry in a few seconds`). 전달된 쓰기가 도착하기 전에 리더가 바뀌면 `503 INTERNAL_ERROR`(`This node is not the cluster leader: retry in a few seconds`)
- `PUT /agents/settings`는 본문이 64 KiB를 넘으면 핸들러 전에 `413`(Echo의 `{"message":"Request Entity Too Large"}`, 응답 봉투가 아님) — 연결값은 모든 매니저에 복제됩니다

### GET /api/v1/agents/status
이 노드의 두 에이전트: 어떻게 설치됐는지, 설정 파일에 무엇이 있는지, 에이전트 쪽에서 볼 때 서버에 붙어 있는지. Zabbix 서버로의 TCP 확인은 3초까지 기다립니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "os": { "id": "ubuntu", "id_like": "debian", "version_id": "24.04", "codename": "noble", "pretty": "Ubuntu 24.04.3 LTS" },
    "zabbix": {
      "state": "installed",
      "version": "7.0.32-2+ubuntu24.04",
      "source": "vendor",
      "service": "active",
      "config": { "server": "192.0.2.10", "server_active": "192.0.2.10", "hostname": "node-a", "host_metadata": "linux-fleet-auto" },
      "connection": { "state": "unreachable", "detail": "dial tcp 192.0.2.10:10051: i/o timeout" }
    },
    "wazuh": {
      "state": "installed",
      "version": "4.14.10-1",
      "held": true,
      "service": "active",
      "config": { "servers": ["192.0.2.10"], "enrollment_manager": "192.0.2.10", "groups": "default" },
      "connection": { "state": "connected", "last_keepalive": "2026-11-26 10:00:00", "last_ack": "2026-11-26 10:00:02" }
    },
    "checked_at": "2026-11-26T10:00:05Z"
  }
}
```

| 필드 | 설명 |
|------|------|
| `os` | `/etc/os-release`: `id`, `id_like`, `version_id`, `codename`, `pretty` |
| `zabbix.state`, `wazuh.state` | 설치 상태(아래 표). `none`이면 다른 필드가 없음 |
| `version` | dpkg의 패키지 버전. Zabbix가 `legacy`면 옛 에이전트(`zabbix-agent`)의 버전 |
| `zabbix.source` | `vendor`(repo.zabbix.com의 빌드 — 버전이 `+ubuntuNN.NN`·`+debianNN`으로 끝남), `distro`(OS 자체 저장소의 패키지), `other`(패키지 없이 설정 파일이나 유닛만) |
| `wazuh.held` | `apt-mark hold`됨. 배포가 걸어 두어, 패키지 화면의 전체 업그레이드가 매니저보다 새 버전으로 올리지 못하게 함 |
| `service` | `systemctl is-active zabbix-agent2`·`wazuh-agent`의 답(`active`, `inactive`, `failed` …, 답이 없으면 `unknown`). `installed`·`unmanaged`일 때만 |
| `zabbix.config` | `/etc/zabbix/zabbix_agent2.conf`의 활성 줄: `server`, `server_active`, `hostname`, `host_metadata`, 그리고 활성 줄이 둘 이상인 키 `duplicates`. 파일이 없으면 없음 |
| `wazuh.config` | `/var/ossec/etc/ossec.conf`: `servers`(`<client><server><address>`, 순서대로), `enrollment_manager`, `groups` |
| `wazuh.config_error` | ossec.conf를 읽지 못한 이유 (`config` 대신) |
| `connection` | 에이전트 쪽에서 본 연결: `state`(아래 표), `detail`(다이얼 오류나 로그 줄 — 비밀처럼 보이는 것은 지움), Wazuh는 `last_keepalive`·`last_ack`(상태 파일에 적힌 그대로). `installed`·`unmanaged`일 때만 |
| `checked_at` | 읽은 시각 |

설치 상태(`state`):

| 값 | 뜻 |
|----|----|
| `none` | 없음 |
| `installed` | 패키지(`zabbix-agent2`·`wazuh-agent`)로 설치됨. 배포가 값을 맞추는 대상 |
| `legacy` | Zabbix만: 옛 에이전트(`zabbix-agent`, agentd)만 있음. 이 기능 밖이라 버전과 출처만 보이고, 배포는 그 서버의 Zabbix를 건너뜀 |
| `unmanaged` | 패키지 밖에서 설치됨(설정 파일이나 유닛만 있음). 보기만 하고 배포는 건너뜀. `apt remove`로 지우고 설정만 남은 패키지(dpkg `config-files`)는 이것이 아니라 `none` — 배포가 다시 설치함 |

연결 상태(`connection.state`) — 서비스가 `active`여도 서버에 닿지 않으면 `connected`가 아닙니다:

| 값 | 에이전트 | 뜻 |
|----|----------|----|
| `connected` | 둘 다 | Zabbix: 서비스가 active이고, ServerActive에 TCP로 닿고, 로그의 마지막 시작(`starting zabbix agent 2`) 뒤 마지막 active check 줄이 실패가 아님(회복 줄 `… is working again`·`active checks on server are active again`이면 붙음). Wazuh: 상태 파일의 `status='connected'` |
| `not_running` | 둘 다 | 서비스가 active가 아님 |
| `no_server` | Zabbix | 설정에 ServerActive가 없음 |
| `unreachable` | Zabbix | ServerActive(포트가 없으면 10051)에 3초 안에 TCP로 닿지 않음. `detail`: 다이얼 오류 |
| `not_registered` | Zabbix | 서버에 닿지만 서버가 이 호스트를 모름(로그의 `no active checks on server [...]: host [...] not found` — 7.0.22 이후는 바로 뒤에 `active checks on server started to fail`이 붙는데 그것은 실패가 아니라 같은 거절) — 자동 등록이 아직 안 됨. `detail`: 그 로그 줄. 에이전트 7.0.10은 거절을 갱신(`RefreshActiveChecks`, 기본 5초)마다 되풀이하고 받아들여지면 아무것도 쓰지 않으므로, 그렇게 되풀이하던 마지막 거절 줄이 갱신 간격의 세 배보다 오래되면(호스트의 시계, 로그 줄의 시각) `connected` |
| `failing` | Zabbix | TCP로는 닿지만 로그의 마지막 active check가 실패: 에이전트가 서버에 닿지 못함(`cannot connect …` 다음 줄 `… started to fail` — `detail`은 그 줄에 앞 줄의 원인을 괄호로), 또는 서버가 다른 이유로 거절(`no active checks on server [...]: <이유>`). `detail`: 그 로그 줄 |
| `pending` | Wazuh | 매니저를 기다리는 중(상태 파일) |
| `disconnected` | Wazuh | 매니저와 끊김(상태 파일) |
| `never` | Wazuh | 상태 파일(`/var/ossec/var/run/wazuh-agentd.state`)이 없음 — 연결한 적 없음 |
| `stale` | Wazuh | 상태 파일이 2분 넘게 바뀌지 않음(돌고 있는 에이전트는 5초마다 다시 씀) |
| `unknown` | 둘 다 | 서비스가 시작·다시 읽는 중(`activating`·`reloading` — `detail`: `<유닛> is reloading`; 배포는 계속 기다림. Wazuh는 처음 붙은 몇 초 뒤 매니저의 공유 설정 때문에 스스로 다시 읽음). Zabbix: ServerActive가 주소 하나가 아님(서버 여럿 등 — 어느 것인지 추측하지 않음), 또는 읽을 로그가 없음(파일이 없거나 `LogType`이 `system`·`console` — 로그 없이는 붙었다고 하지 않음). Wazuh: 상태 파일의 `status`가 모르는 값. `detail`에 그 까닭 |

Zabbix 로그는 설정 파일의 `LogFile`(없으면 에이전트 기본값 `/tmp/zabbix_agent2.log`)의 마지막 64 KiB만 읽습니다. 배포판과 벤더의 설정은 `/var/log/zabbix/zabbix_agent2.log`입니다. 그 끝에 에이전트의 시작 줄이 없으면 logrotate가 옮긴 `<LogFile>.1`(압축된 것은 아님)의 마지막 64 KiB를 앞에 붙여 읽습니다 — 에이전트는 거절·실패를 처음 한 번만 쓰므로, 회전 뒤의 지금 로그만으로는 붙지 않은 에이전트가 붙은 것처럼 읽힙니다. 둘 다 시작 줄이 없으면 지금 로그만 읽습니다.

---

### GET /api/v1/agents/settings
클러스터의 연결값. 받은 매니저의 복제 상태에서 답합니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "zabbix": { "server": "192.0.2.10", "server_active": "192.0.2.10", "host_metadata": "linux-fleet-auto" },
    "wazuh": { "manager": "192.0.2.10", "groups": "", "version": "4.14.10" },
    "updated_at": "2026-11-26T09:00:00Z",
    "updated_by": "admin",
    "saved": true
  }
}
```

저장한 적이 없으면 `saved: false`이고, 값은 `wazuh.version`(`"4.14.10"`)말고 모두 빈 값이며 `updated_at`·`updated_by`는 없습니다.

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터가 아님(`Cluster not configured`) |
| `INTERNAL_ERROR` | 500 | 복제 상태의 값을 읽지 못함 |

---

### PUT /api/v1/agents/settings
연결값을 통째로 바꿉니다(리더). 본문에 없는 값은 빈 값이 됩니다. 값을 저장할 뿐 서버의 설정 파일은 바꾸지 않습니다 — 배포(내장 작업)를 다시 돌리면 그때 맞춥니다. Wazuh 그룹과 Zabbix HostMetadata는 새로 등록하는 서버에만 효력이 있습니다: 배포는 이미 등록된 서버를 이 값 때문에 다시 등록하지 않습니다.

**Request Body:**
```json
{
  "zabbix": { "server": "192.0.2.10,198.51.100.0/24", "server_active": "zbx.example.net:10051", "host_metadata": "linux-fleet-auto" },
  "wazuh": { "manager": "192.0.2.10", "groups": "default,web", "version": "4.14.10" }
}
```

| 필드 | 설명 |
|------|------|
| `zabbix.server` | passive 검사를 허용할 주소: IP(v4·v6), DNS 이름(253자까지), CIDR의 쉼표 목록(16개까지, 포트 없음) |
| `zabbix.server_active` | active 검사를 보낼 곳 하나: `host`, `host:port`, `[IPv6]:port`(포트 1–65535, 없으면 10051) |
| `zabbix.host_metadata` | 자동 등록 메타데이터. UTF-8 255바이트까지, 줄바꿈 같은 제어 문자 없음 |
| `wazuh.manager` | 매니저 주소: IP 또는 DNS 이름 |
| `wazuh.groups` | 등록 그룹의 쉼표 목록(영문자·숫자·`_`·`.`·`-`, 255자까지). 비우면 `default` |
| `wazuh.version` | 설치할 에이전트 버전 `x.y.z`. 비우면 `4.14.10`. 매니저보다 새 에이전트는 매니저가 거부하므로 저장소의 최신이 아니라 이 버전을 깔고 hold함 |

Zabbix는 셋 중 하나라도 있으면 `server`와 `server_active`가 둘 다 있어야 하고, Wazuh는 `groups`가 있으면 `manager`가 있어야 합니다. 모두 비우면 그 에이전트는 설정되지 않은 것입니다(배포가 `SERVER_AGENT_NOT_CONFIGURED`로 거부). IPv6 zone(`%eth0`)은 받지 않습니다. 검사 전에 정규화합니다: 값마다 앞뒤 공백을 지우고, 쉼표 목록의 빈 항목을 빼고, 빈 버전을 기본값으로 채웁니다. 저장하는 것도 정규화된 값입니다. `updated_at`·`updated_by`·`saved`는 본문에 있어도 쓰지 않습니다 — 리더가 저장한 시각과 요청한 운영자를 적습니다.

**Response (200):** `GET /agents/settings`와 같은 모양으로 저장한 값(`saved: true`).

**에러 응답:**
| 코드 | HTTP 상태 | 조건 |
|------|-----------|------|
| `INVALID_REQUEST` | 400 | 클러스터가 아님(`Cluster not configured`), 읽을 수 없는 본문 |
| `SERVER_AGENT_SETTINGS_INVALID` | 400 | 값이 규칙에 맞지 않음. `details.field`: 처음 거부한 값, `message`: `<field>: <이유>` |
| `INTERNAL_ERROR` | 503 | 리더가 따라잡는 중, 또는 전달된 쓰기가 도착하기 전에 리더가 바뀜 |
| `INTERNAL_ERROR` | 500 | 복제 상태에 쓰지 못함 |

---

### 서버 에이전트 오류 코드

| 코드 | HTTP 상태 | details | 의미 |
|------|-----------|---------|------|
| `SERVER_AGENT_SETTINGS_INVALID` | 400 | `field` | 연결값이 규칙에 맞지 않음(`PUT /agents/settings`). `field`는 값의 JSON 경로: `zabbix.server`, `zabbix.server_active`, `zabbix.host_metadata`, `wazuh.manager`, `wazuh.groups`, `wazuh.version` |
| `SERVER_AGENT_NOT_CONFIGURED` | 400 | `agent` | `agent` 단계가 있는 작업의 미리 보기·시작인데 그 에이전트의 연결값이 저장되지 않음(`Save the <agent> connection values on the agents page first`) |
| `SERVER_AGENT_SKIPPED` | 409 | `agent`, `why`, 경우에 따라 `installed`·`version`·`os` | 노드가 그 에이전트를 건드리지 않음: 미리 보기의 판정(`refused`)과 노드 작업 잡의 시작 거부. 실행은 그 단계를 건너뜀(`skipped`, `summary`: 노드의 문장, `code`·`details`: 이 코드와 details)으로 기록하고 다음 단계로 감. `why`: `os`(Debian·Ubuntu 계열이 아님, `os`), `legacy`(옛 Zabbix 에이전트만 있음), `unmanaged`(패키지 밖에서 설치됨), `no_package`(벤더 저장소에도 OS 저장소에도 `zabbix-agent2`가 없음, `os`), `newer`(깔린 Wazuh가 정한 버전보다 새것 — 내리지 않음, `installed`·`version`) |

---

## WireGuard — 피어 관리 API (v0.28.0+)

UI에서 raw 설정을 직접 편집하지 않고 피어를 관리. 설정 파일(`.conf`)이 진실의 원천(reboot 후에도 유지)이고, 인터페이스가 up이면 `wg set`으로 즉시 라이브 반영(best-effort)됩니다. 클라이언트 설정과 QR 코드는 **브라우저에서** 조립/렌더링되며 서버는 클라이언트 private key를 저장하지 않습니다.

### POST /api/v1/network/wireguard/keypair
WireGuard 키페어 생성 (`wg genkey` + `wg pubkey`).

- **인증 필요**: 예
- **Request Body:** 없음 (빈 POST)

**Response (200):** `{ "private_key": "...", "public_key": "..." }`

---

### POST /api/v1/network/wireguard/configs/:name/peers
인터페이스 설정에 `[Peer]` 블록을 추가하고, up 상태면 라이브 반영.

- **인증 필요**: 예
- **Path**: `name` — 인터페이스/설정 이름

**Request Body:**
```json
{
  "public_key": "string",
  "preshared_key": "string",
  "allowed_ips": ["10.0.0.2/32"],
  "endpoint": "host:port",
  "persistent_keepalive": 25
}
```

| 필드 | 타입 | 필수 | 설명 |
|------|------|------|------|
| `public_key` | string | 예 | 피어 공개키 (base64, 서버 검증) |
| `preshared_key` | string | 아니오 | PSK (검증됨; 라이브 PSK 적용은 생략하고 설정 파일에 의존) |
| `allowed_ips` | string[] | 예 | 1개 이상의 CIDR (예: `10.0.0.2/32`) |
| `endpoint` | string | 아니오 | `host:port` |
| `persistent_keepalive` | number | 아니오 | 0–65535 |

**Response (200):** `{ "message": "peer added", "public_key": "..." }`

**에러 응답:** `INVALID_NAME`(400), `INVALID_VALUE`(400 키/CIDR/엔드포인트), `NOT_FOUND`(404 설정 없음), `CONFLICT`(409 동일 public_key 중복).

---

### DELETE /api/v1/network/wireguard/configs/:name/peers
공개키로 `[Peer]` 블록 삭제 후, up 상태면 라이브 제거. 키는 **쿼리 파라미터**로 전달합니다 (WireGuard 키는 base64라 `/`·`+`를 포함해 path 라우팅을 깨뜨림).

- **인증 필요**: 예
- **Path**: `name` — 인터페이스/설정 이름
- **쿼리 파라미터**: `public_key` — 삭제할 피어 공개키 (필수)

**Response (200):** `{ "message": "peer removed", "public_key": "..." }`

**에러 응답:** `INVALID_NAME`(400), `INVALID_VALUE`(400 잘못된 키), `NOT_FOUND`(404 설정/피어 없음).

---

### POST /api/v1/network/wireguard/configs/:name/autostart
부팅 시 자동 시작(`wg-quick@<name>` systemd enable/disable) 토글.

- **인증 필요**: 예
- **Path**: `name` — 인터페이스/설정 이름

**Request Body:** `{ "enabled": true }`

**Response (200):** `{ "message": "autostart updated", "enabled": true }`

**에러 응답:** `WG_RESOLVCONF_MISSING`(409, `details.iface`) — 켜려는 설정에 `DNS =`가 있는데 호스트에 `resolvconf`가 없음(Debian·Proxmox VE 기본). wg-quick이 부팅 때 실패하므로 거부한다. `POST /network/wireguard/interfaces/:name/up`도 같은 조건으로 거부한다.

지금 상태는 `GET /network/wireguard/interfaces`(와 `/interfaces/:name`)의 각 인터페이스에 `autostart`(boolean)로 옵니다. `systemctl is-enabled wg-quick@<name>`이 `enabled`이면 `true`, `enabled-runtime`(다음 부팅에 사라짐)·`disabled`·`linked`·`masked`·`not-found`이면 `false`. `static`·`indirect`처럼 다른 유닛이 정하는 답, `systemctl`이 없거나 답하지 않을 때는 **필드를 빼서** 모름을 나타냅니다(`false`가 아님). 이 필드가 없는 이전 노드도 같은 모양이므로, 화면은 필드가 없으면 켜기·끄기 두 버튼을 그대로 보입니다.

---

## 호스트 네트워크 — 쓰기 가능 여부와 링크 종류

### GET /api/v1/network/capabilities
패널이 이 호스트의 네트워크를 바꿀 수 있는지. 패널은 netplan으로만 쓰며, Proxmox VE에서는 netplan 파일이 있어도 쓰지 않는다(모든 게스트가 걸린 브리지를 Proxmox가 관리).

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": { "stack": "ifupdown2", "platform": "pve", "writable": false, "reason": "Proxmox VE manages this host's network; change it in the Proxmox web UI (:8006) under Node → System → Network" }
}
```

| 필드 | 설명 |
|------|------|
| `stack` | 네트워크 설정을 쓰는 것: `netplan` \| `ifupdown2` \| `ifupdown` \| `networkmanager` \| `unknown` |
| `platform` | Proxmox VE면 `pve`, 아니면 os-release ID |
| `writable` | `stack`이 `netplan`이고 Proxmox VE가 아닐 때만 `true` |
| `reason` | 쓸 수 없는 이유(영어, API용). 화면은 `platform`·`stack`으로 직접 문구를 만든다 |

`writable`이 `false`이면 `PUT /network/interfaces/:name`, `POST /network/apply`, `PUT /network/dns`, `POST /network/bonds`, `DELETE /network/bonds/:name`은 아무것도 건드리기 전에(롤백 기준점 기록 포함) `NETWORK_READ_ONLY`(409, `details.stack`)로 거부한다. 이 엔드포인트가 없는(이전 버전) 노드는 쓸 수 있는 것으로 본다.

### 인터페이스의 `kind`·`master`
`GET /network/status`·`/network/interfaces`의 각 인터페이스는 `ip -d -j link show`에서 읽은 두 필드를 더 싣는다.

| 필드 | 설명 |
|------|------|
| `kind` | 커널의 링크 종류 `linkinfo.info_kind`: `bridge`, `bond`, `vlan`, `veth`, `tun`, `wireguard`… 물리 NIC과 루프백은 `""` |
| `master` | 이 인터페이스가 포트로 속한 브리지·본드 이름 (없으면 생략). 포트는 master를 통해 설정하므로 화면은 Configure를 내놓지 않는다 |

화면은 이 둘로 물리 / 브리지 / 본드 / VLAN / 가상 / "VM·CT"(tap*, fwbr*, fwpr*, fwln*, vmbr*·fwbr*에 붙은 veth — 접힘) / Docker(docker0·br-*와 거기 붙은 veth)로 묶는다.

---

## LAN 스캔 (`/api/v1/network/scan`)

이 노드가 붙어 있는 LAN의 기기와 열린 포트를 nmap으로 찾는다. 운영자가 요청할 때와, 망마다 정한 주기(`PUT /network/scan/schedule`, 기본 끔)에 돈다. 노드별 상태라 `?node=`로 다른 노드의 것을 다룬다. 모든 경로가 바로 답하고(스캔은 `POST`가 답한 뒤에도 계속 돈다) 클러스터 프록시의 gRPC 30초 한도와 무관하다. 망마다 마지막 **성공** 결과를 이 노드의 DB(`lan_scans`)에 저장하고, 성공한 스캔마다 찾은 기기를 MAC으로 **기기 대장**(`lan_devices`)에, 어느 MAC이 어느 주소를 언제 썼는지를 `lan_claims`에 남긴다(아래 "기기 대장"). 모두 패널 재시작·업데이트 뒤에도 남는다. 복제하지 않는다 — 여러 노드의 대장은 화면이 MAC으로 합친다.

**스캔할 수 있는 망:** 켜져 있고(`UP`) broadcast이며 6바이트 MAC이 있는 인터페이스의 IPv4 사설(RFC 1918) 주소가 속한 망. 이름이 `docker`·`br-`·`veth`·`podman`·`cni`·`flannel`·`virbr`·`lxcbr`·`lxdbr`·`incusbr`·`vboxnet`·`vmnet`으로 시작하는 인터페이스(컨테이너·VM용 브리지)와 `zt`로 시작하는 인터페이스(ZeroTier 오버레이)는 뺀다 — Proxmox VE의 `vmbr0`은 LAN이므로 포함. 공인·링크 로컬(169.254/16)·CGNAT(Tailscale 100.64/10)·IPv6 주소, MAC이 없는 인터페이스(루프백·WireGuard·Tailscale)는 목록에 없다. /20~/30은 스캔 가능, /20보다 넓으면 `scannable: false, reason: "too_large"`로 목록에만, /31·/32는 목록에서 뺀다. 같은 망이 두 번 나오면(두 인터페이스, 보조 주소) 처음 것 하나만. 게이트웨이는 `ip -4 route show default` 중 **그 인터페이스**(`dev`)의 default 경로 next hop으로, 그 망 안에 있을 때만.

**명령:** 기기 찾기 `nmap -sn -oX <파일> <cidr>`(한도 2분), 포트 확인 `nmap -sS -T4 --max-retries 2 --host-timeout 30s -oX <파일> <cidr>`(nmap 기본 1000 TCP 포트, 한도 6분). `<cidr>`는 서버 자신의 목록에 있는 문자열이며 요청의 문자열이 아니다. XML은 0700 임시 디렉터리의 파일로 받고(nmap 경고가 stderr로 섞이므로 출력에서 읽지 않는다) 읽은 뒤 지운다. 노드당 한 번에 하나. `<runstats><finished exit="success">`로 끝나지 않는 출력은 저장하지 않는다. nmap 출력은 응답에 넣지 않고 로그(`component=lanscan`)에만 남긴다.

### GET /api/v1/network/scan

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "installed": true,
    "networks": [
      {"cidr": "10.20.30.0/24", "interface": "eth0", "address": "10.20.30.26", "mac": "02:42:ac:14:1e:1a",
       "gateway": "10.20.30.1", "scannable": true, "reason": ""}
    ],
    "running": {"network": "10.20.30.0/24", "ports": true, "started_at": "2026-11-22T02:12:04Z", "scheduled": false},
    "last": {"network": "10.20.30.0/24", "ports": true, "state": "done", "at": "2026-11-22T02:13:08Z", "scheduled": false},
    "results": [
      {"network": "10.20.30.0/24", "interface": "eth0", "address": "10.20.30.26", "gateway": "10.20.30.1", "ports": true,
       "ports_at": "2026-11-22T02:13:08Z", "started_at": "2026-11-22T02:12:04Z", "finished_at": "2026-11-22T02:13:08Z",
       "hosts": [
         {"ip": "10.20.30.1", "mac": "02:42:ac:14:1e:01", "vendor": "Example Electronics", "hostname": "router.lan",
          "self": false, "timed_out": false, "ports": [{"port": 80, "proto": "tcp"}]}
       ]}
    ],
    "devices": [
      {"mac": "02:42:ac:14:1e:1f", "name": "", "note": "", "kind": "", "labelled_at": "", "acked": false, "watch": false,
       "network": "10.20.30.0/24", "ip": "10.20.30.31", "vendor": "Espressif", "hostname": "",
       "first_seen": "2026-11-21T09:00:00Z", "last_seen": "2026-11-22T02:13:08Z"}
    ],
    "conflicts": [
      {"network": "10.20.30.0/24", "ip": "10.20.30.12", "macs": ["02:42:ac:14:1e:0c", "02:42:ac:14:1e:4d"]}
    ],
    "schedules": [
      {"network": "10.20.30.0/24", "interval_minutes": 60, "ports_daily": false,
       "last_run": "2026-11-22T02:00:00Z", "next_run": "2026-11-22T03:00:00Z", "paused_reason": ""}
    ]
  }
}
```

| 필드 | 설명 |
|------|------|
| `installed` | nmap이 PATH에 있는지. `false`면 화면은 그 자리에서 그 노드에 nmap을 설치한다(`POST /packages/install`, 클러스터에서는 브라우저가 고른 노드가 아니라 이 노드의 `?node=`로) |
| `networks` | 위 규칙의 망 목록, 인터페이스 순. null이 아님. `mac`은 인터페이스의 MAC(소문자), `gateway`는 없으면 `""`, `reason`은 스캔 가능하면 `""` |
| `running` | 진행 중인 스캔, 없으면 `null`. `scheduled`: 주기가 시작한 스캔이면 `true` |
| `last` | 패널이 켜진 뒤 마지막 스캔이 어떻게 끝났는지, 없으면 `null`. 메모리에만 있다. `state`: `done` \| `failed` \| `timeout` \| `cancelled`, `at`: 끝난 시각, `scheduled`: 주기가 시작한 스캔이면 `true`. `last`가 끝났다고 말하면 그 결과는 이미 `results`에 있다 |
| `results` | **지금 목록에 있는 망**의 마지막 성공 결과만, `networks` 순. null이 아님. 실패·시간 초과·취소된 스캔은 이전 결과를 지우지 않는다 |
| `results[].ports` | **이 스캔이** 포트를 확인했는지 |
| `results[].ports_at` | 포트를 마지막으로 확인한 때. 한 번도 안 했으면 `""`. 포트 스캔은 끝난 시각으로 정하고, 기기 찾기만 한 스캔은 이전 결과의 것을 물려받는다(아래) |
| `results[].hosts` | 상태가 up인 기기, IPv4 주소 순. null이 아님 |
| `hosts[].mac` | 소문자. nmap은 자기 자신의 MAC을 모르므로 `self` 기기에는 스캔한 인터페이스의 MAC을 채운다 |
| `hosts[].vendor` / `hostname` | nmap이 MAC으로 찾은 제조사 / 첫 이름(역방향 DNS). 모르면 `""` |
| `hosts[].self` | 스캔한 노드 자신(nmap의 `reason="localhost-response"`) |
| `hosts[].timed_out` | 포트 확인이 `--host-timeout`으로 포기한 기기. 포트 목록이 불완전하거나 비어 있다 |
| `hosts[].ports` | **열린** 포트만, 번호 순(`proto`는 `tcp`). null이 아님 — 열린 포트가 없거나 확인한 적 없는 기기는 `[]`. nmap의 서비스 이름은 표에서 고른 추측이라 싣지 않는다 |
| `devices` | 이 노드의 기기 대장 전체, MAC 순. null이 아님. 아래 "기기 대장" |
| `conflicts` | `lan_claims`에서 두 개 이상의 MAC이 **겹치는 기간에** 쓴 주소, 망·주소 순. `macs`는 다른 MAC과 겹친 것만, 정렬. 없으면 `[]` |
| `schedules` | 이 노드가 주기를 가진 망마다 하나(행이 있는 망 전부, 더는 붙어 있지 않은 망 포함), 망 주소 순. null이 아님. 아래 "주기 스캔" |

시각은 서버가 적는 것은 모두 RFC 3339 UTC(`…Z`, 초 단위). `labelled_at`만 예외로, 페이지가 보낸 값을 그대로 둔다.

**기기 찾기만 한 스캔은 포트를 지우지 않는다:** 저장되는 결과의 호스트 목록은 새 스캔의 것이고, 이전 결과에 있던 기기는 그때의 `ports`·`timed_out`을 물려받는다. 같은 기기는 MAC으로 찾고, 어느 한쪽에 MAC이 없으면 주소로 찾는다. 같은 주소라도 MAC이 다르면 다른 기기라 물려받지 않는다. 처음 나타난 기기는 `[]`.

**에러:** `500 NETWORK_ERROR` 인터페이스를 읽을 수 없음, `500 DB_ERROR` 저장된 결과·대장·주기를 읽을 수 없음.

### POST /api/v1/network/scan

**Request:**
```json
{ "network": "10.20.30.0/24", "ports": true }
```
`network`는 `GET`이 `scannable: true`로 준 `cidr`과 **글자 그대로** 같아야 한다(`10.20.30.5/24`, 공백이 붙은 값, 이를 품는 더 넓은 망도 거부). `ports`가 `false`(또는 없음)면 기기 찾기만.

**Response (200):** `{"success": true, "data": {"started": true}}` — 스캔은 뒤에서 돈다. 끝은 `GET`의 `running`이 `null`이 되고 `last`가 채워지는 것으로 안다.

**에러:**
- `400 INVALID_REQUEST` — 본문을 읽을 수 없거나 `network`가 비어 있음
- `400 LAN_SCAN_NETWORK_NOT_ALLOWED` — 이 노드의 스캔 가능한 망이 아님. 아무것도 실행하지 않는다
- `503 TOOL_NOT_INSTALLED` — nmap이 없음
- `409 LAN_SCAN_IN_PROGRESS` — 이 노드에서 스캔이 이미 진행 중

### DELETE /api/v1/network/scan
진행 중인 스캔을 멈춘다(nmap 종료). 끝날 때까지 최대 10초 기다린 뒤 답하므로, 바로 다음 `GET`의 `last.state`는 `cancelled`다. 저장된 결과는 그대로.

**Response (200):** `{"success": true, "data": {"cancelled": true}}` — 진행 중인 스캔이 없었으면 `false`. 같은 순간에 스스로 끝난 스캔은 `done`으로 저장될 수 있으며 `last.state`가 실제 결과를 말한다. 주기가 시작한 스캔도 같은 방법으로 멈춘다.

이 경로가 없는 이전 버전 노드는 `404`로 답한다.

### 기기 대장

성공한 스캔(수동이든 주기든)이 끝나면, MAC이 있는 기기마다(스캔한 노드 자신은 그 인터페이스의 MAC으로):

1. `lan_devices`에 upsert — `network`·`ip`·`last_seen`(끝난 시각)은 새 값으로, `vendor`·`hostname`은 빈 값이 아닐 때만 바꾸고, `first_seen`은 처음 한 번만.
2. `lan_claims`의 `(network, ip, mac)` — 마지막으로 본 뒤 24시간 안에 다시 보이면 `last_at`만 늘리고, 처음이거나 24시간 넘게 안 보였다가 다시 보이면 `first_at = last_at = 지금`. 이어서 `last_at`이 48시간보다 오래된 행을 지운다.
3. 이름표가 없고(`labelled_at = ""`) 14일 넘게 안 보인 기기를 지운다. 이름표가 있는 기기는 `DELETE`할 때까지 남는다.
4. 같은 트랜잭션에서 그 망(`network`가 스캔한 망인 기기)의 연속으로 못 찾은 횟수(`lan_devices.missed`, 응답에는 없음)를 센다 — 이번에 찾은 기기는 `0`, 못 찾은 기기는 `+1`. 다른 망의 기기와 이 노드가 본 적 없는 기기는 그대로.

저장이 끝나면(실패·시간 초과·취소된 스캔은 제외) 그 스캔이 알게 한 것을 이 노드의 LAN 알림 규칙(아래 "알림"의 `lan_*`)에 넘긴다:

- **새 기기** — 이번 스캔이 대장에 처음 넣은 MAC(전에 행이 없던 MAC. 다른 노드가 본 기기에 이름표만 달아 행이 있던 MAC은 아니다). 그 망의 기기가 대장에 하나도 없던 스캔(그 망의 첫 스캔)은 모두가 한꺼번에 새로 보이므로 새 기기로 치지 않는다.
- **안 보임** — 지켜보는(`watch`) 그 망의 기기 중 이번 스캔으로 `missed`가 **정확히 2**가 된 것(연속 두 번째로 못 찾음). 세 번째부터는 다시 알리지 않는다.
- **다시 보임** — 지켜보는 기기 중 `missed`가 2 이상이던 것을 이번 스캔이 찾음. 한 번만 못 찾았다가 찾은 것은 아니다.
- **주소 충돌** — 확실한 것 먼저: 이번 스캔에서 그 망 주기의 `known`이 클러스터 노드의 것이라 한 주소에 그 노드의 MAC이 아닌 MAC이 응답함(주기의 `conflict` 멈춤과 같은 규칙 — 스캔한 노드 자신의 응답과 MAC이 없는 응답은 따지지 않는다). 이어서 의심되는 것: 위 `conflicts`와 같은 `lan_claims`의 겹침 중 그 망의 것, 확실한 것으로 이미 나온 주소는 빼고. 이 중 **새 소식**만 넘긴다 — 이 노드가 알린 충돌을 `lan_conflict_notes`에 (망, 주소, 확실/의심)마다 마지막으로 본 때와 함께 적어 두고, 적힌 것이 없거나 마지막으로 본 때가 이번 스캔보다 24시간 넘게 앞선 충돌만 알린다. 지금의 충돌은 모두 이번 스캔 시각으로 적고, 그 망에서 24시간 넘게 안 보인 행은 지운다(같은 트랜잭션). 그래서 충돌은 처음 보일 때 한 번 알리고, 스캔마다 계속 보여도, 한 스캔에서 빠졌다가(ARP 경합) 하루 안에 다시 보여도 다시 알리지 않으며, 하루 넘게 없다가 돌아오면 다시 알린다. 패널을 재시작해도 기억한다. 한 주소의 확실한 충돌과 의심되는 충돌은 따로 알린다. 위 `GET`의 `conflicts`는 이와 상관없이 지금 있는 것을 모두 보여 준다.

`devices[]`의 필드:

| 필드 | 설명 |
|------|------|
| `mac` | 소문자, 콜론 구분 |
| `name` / `note` / `kind` | 운영자가 적은 이름표. `kind`: `""`(안 정함) · `router` · `switch` · `ap` · `server` · `nas` · `pc` · `phone` · `tv` · `camera` · `printer` · `iot` · `other` |
| `labelled_at` | 이름표를 마지막으로 쓴 때. 한 번도 안 썼으면 `""`. 여러 노드를 합칠 때 최신이 이긴다 |
| `acked` | 새 기기 표시를 운영자가 확인함 |
| `watch` | 운영자가 "지켜보기"로 표시한 기기. 이름표와 함께 쓴다. `lan_device_down` 알림 규칙이 이 기기들만 본다 |
| `network` / `ip` / `vendor` / `hostname` | 이 노드가 마지막으로 본 모습. 다른 노드가 본 기기에 이름표만 단 경우 `""` |
| `first_seen` / `last_seen` | 이 노드가 처음·마지막으로 본 때. 본 적 없으면 `""` |

### PUT /api/v1/network/devices/:mac
기기에 이름표를 단다. `:mac`은 `net.ParseMAC`이 읽는 어떤 꼴이든(`02:42:ac:14:1e:1f`, `02-42-AC-14-1E-1F`, `0242.ac14.1e1f`; 콜론을 `%3A`로 이스케이프해도 된다) 6바이트여야 하며, 소문자로 저장한다. 이 노드가 본 적 없는 MAC도 받는다(다른 노드가 본 기기의 이름표를 이 노드에도 두기 위해) — 본 적 없는 칸은 `""`로 남는다.

**Request:**
```json
{ "name": "거실 TV", "note": "벽걸이, HDMI 2", "kind": "tv", "labelled_at": "2026-11-22T03:00:00.250Z", "watch": true }
```
- `name`·`note`는 앞뒤 공백을 지우고 검사한다. `name`은 64자(바이트가 아니라 문자)까지, 제어 문자 없이 한 줄. `note`는 500자까지, 줄바꿈·탭은 되고 그 밖의 제어 문자는 안 된다. 빈 값이면 지운다.
- `labelled_at`(선택): 있으면 RFC 3339여야 하며 **보낸 그대로** 저장한다 — 화면이 한 이름표를 여러 노드에 쓸 때 노드들이 같은 시각을 갖게. 없으면 서버의 지금.
- `watch`(선택, `true`|`false`): 있으면 이름표와 함께 쓴다. 없으면 저장된 값을 그대로 둔다(처음 생기는 행은 `false`). 화면이 이름표처럼 여러 노드에 쓴다.
- 그 시각이 저장된 `labelled_at`보다 **이르면** 아무것도 바꾸지 않고(`watch` 포함) 저장된 기기로 `200`을 답한다(같은 시각은 쓴다). 서버의 지금을 쓰는 요청에도 같은 규칙이 적용된다.

**Response (200):** 저장된 기기(`devices[]` 한 항목과 같은 모양).

**에러:**
- `400 LAN_DEVICE_INVALID` — `details.field`: `mac` \| `name` \| `note` \| `kind` \| `labelled_at`. 아무것도 쓰지 않는다
- `400 INVALID_REQUEST` — 본문이 JSON이 아니거나 필드 타입이 틀림(`"watch": "yes"` 등)

### POST /api/v1/network/devices/:mac/ack
새 기기 표시를 확인한다. **Response (200):** `{"success": true, "data": {"acked": true}}`

**에러:** `404 LAN_DEVICE_NOT_FOUND` — 이 노드의 대장에 없는 MAC(만들지 않는다), `400 LAN_DEVICE_INVALID`(`field: mac`).

### DELETE /api/v1/network/devices/:mac
기기를 잊는다(이름표와 그 MAC의 `lan_claims`까지). 아직 망에 있으면 다음 스캔이 이름표 없는 기기로 다시 찾는다.

**Response (200):** `{"success": true, "data": {"deleted": true}}` — 대장에 없었으면 `false`.

**에러:** `400 LAN_DEVICE_INVALID`(`field: mac`).

### POST /api/v1/network/devices/:mac/wake
대장에 있는 기기에 Wake-on-LAN 매직 패킷을 보낸다. 매직 패킷(0xFF 6바이트 + MAC 16번, 102바이트)을 UDP로 그 망의 **브로드캐스트 주소 9번 포트**에, 이 노드의 그 망 주소에서(그 인터페이스로 나가게) **3번** 보낸다. 켜졌는지는 여기서 알 수 없다 — 다음 스캔에서 보인다. 기기에서 Wake-on-LAN이 켜져 있어야 하고, 다른 서브넷으로는 보내지 않는다.

**Request:**
```json
{ "network": "10.20.30.0/24" }
```
- `:mac`은 다른 기기 경로와 같이 읽는다.
- `network`는 `POST /network/scan`과 똑같이 검사한다 — 이 노드의 스캔 가능한 망의 `cidr`과 글자 그대로 같아야 한다.
- MAC은 **이 노드의 대장에** 있어야 한다(이름표만 단 MAC 포함). 패널이 아는 기기를 깨우는 경로이지 임의 패킷을 보내는 경로가 아니다.

**Response (200):** `{"success": true, "data": {"sent": 3}}`

**에러:** 거부되면 아무것도 보내지 않는다.
- `400 LAN_DEVICE_INVALID` — `details.field`: `mac`
- `400 INVALID_REQUEST` — 본문을 읽을 수 없거나 `network`가 비어 있음
- `400 LAN_SCAN_NETWORK_NOT_ALLOWED` — 이 노드의 스캔 가능한 망이 아님
- `404 LAN_DEVICE_NOT_FOUND` — 이 노드의 대장에 없는 MAC
- `500 NETWORK_ERROR` — 인터페이스를 읽을 수 없거나 패킷을 보내지 못함(원인은 로그 `component=lanscan`에만)
- `500 DB_ERROR` — 대장을 읽을 수 없음

### 주기 스캔

주기는 **그 노드의 설정**이다(같은 LAN에 노드가 여럿이면 한 노드에만 켠다). 노드마다 고루틴 하나가 1분마다 깨어나고, 패널이 시작한 뒤 2분 동안은 아무것도 하지 않는다. 깰 때마다 주기가 켜진(`interval_minutes > 0`) 망을 망 순서로 보고:

- **멈춤**(`paused_reason`) — `no_tool`: nmap이 없음 · `gone`: 이 노드가 더는 그 망에 없거나 스캔할 수 없음 · `conflict`: 그 망의 저장된 결과에서, `known`이 클러스터 노드의 것이라 한 주소에 그 노드의 MAC이 아닌 MAC이 응답함(스캔한 노드 자신의 응답과 MAC이 없는 응답은 따지지 않는다). 중복 주소가 있는 LAN에서 ARP 스캔은 스캔하는 서버의 ARP 표를 다른 기기로 뒤집어 진짜 주인과의 연결을 끊을 수 있어서, 주기가 그 기회를 거듭 주지 않게 멈춘다. 수동 스캔은 막지 않으며, 충돌이 없는 결과가 저장되면 다시 돈다. 멈춘 이유가 바뀔 때만 로그(`component=lanscan`)에 한 줄 남긴다.
- **아무 스캔이나 진행 중이면** 조용히 넘어간다.
- 그 밖에는 `ports_daily`이고 마지막 주기 포트 스캔이 24시간 전이거나 없었으면 **포트 스캔**, 아니면 `last_run`에서 주기가 지났거나 없었으면 **기기 찾기**. 한 번 깰 때 최대 하나만 시작한다.
- `last_run`(포트 스캔이면 `last_ports_run`도)은 스캔을 **시작할 때** 적는다 — 실패한 스캔을 매분 다시 하지 않게.

주기 스캔은 수동 스캔과 똑같이 돈다(같은 잠금, 같은 저장). `running`·`last`의 `scheduled`가 `true`일 뿐이다.

`schedules[]`의 필드: `network`, `interval_minutes`(0=끔), `ports_daily`, `last_run`(마지막으로 시작한 때, 없으면 `""`), `next_run`(다음에 돌 때 — 끔이거나 멈췄으면 `""`; 때가 지났으면 지금, 패널 시작 후 2분 안이면 그 2분이 끝나는 때), `paused_reason`(`""` · `no_tool` · `gone` · `conflict`; 끈 주기는 `""`).

### PUT /api/v1/network/scan/schedule

**Request:**
```json
{ "network": "10.20.30.0/24", "interval_minutes": 60, "ports_daily": false,
  "known": [{"address": "10.20.30.12", "macs": ["02:42:ac:14:1e:0c"]}] }
```
- `network`: `POST /network/scan`과 똑같이 검사한다 — 이 노드의 스캔 가능한 망의 `cidr`과 글자 그대로 같아야 한다.
- `interval_minutes`: `0`(끔) · `15` · `60` · `360` · `1440`.
- `known`: 화면이 아는 그 망의 클러스터 노드들 — 주소(IPv4)와 그 노드 인터페이스의 MAC 1~16개, 64개까지. 보낸 그대로 저장한다(MAC은 소문자로). 없으면 `[]`.
- 다시 보내면 주기·포트·`known`을 바꾸고 `last_run`은 그대로 둔다.

**Response (200):** 저장된 주기(`schedules[]` 한 항목과 같은 모양).

**에러:**
- `400 INVALID_REQUEST` — 본문을 읽을 수 없거나 `network`가 비어 있음
- `400 LAN_SCAN_NETWORK_NOT_ALLOWED` — 이 노드의 스캔 가능한 망이 아님
- `400 LAN_SCHEDULE_INVALID` — `details.field`: `interval_minutes` \| `known`. 아무것도 쓰지 않는다

### 랙

운영자가 화면에서 그린 랙 — 어느 기기가 랙의 몇 번째 칸(U)에 있는지. 서버는 저장하고 검사할 뿐 그리지 않는다. 노드별로 이 노드의 DB(`lan_racks`)에 두고 복제하지 않는다 — 화면이 한 랙을 같은 `updated_at`으로 여러 노드에 쓰고, 노드마다 가진 것과 받은 것 중 **새 것**을 남긴다. 운영자가 지운 랙은 표시(`"deleted": true`)로 남겨, 그때 꺼져 있던 노드가 옛 랙을 되살리지 않게 한다.

**랙 문서(`doc`):**
```json
{ "name": "Main rack", "units": 12, "deleted": false,
  "items": [{"id": "a1", "u": 1, "height": 2, "kind": "node", "node": "<클러스터 노드 ID>"},
            {"id": "a2", "u": 3, "height": 1, "kind": "device", "mac": "02:42:ac:14:1e:29"},
            {"id": "a3", "u": 12, "height": 1, "kind": "text", "text": "Patch panel"}] }
```

| 필드 | 설명 |
|------|------|
| `name` | 랙 이름. 앞뒤 공백을 지우고 1~64자(바이트가 아니라 문자), 제어 문자 없이 한 줄 |
| `units` | 랙 높이(칸 수), 정수 1~60 |
| `deleted` | 운영자가 지운 랙 |
| `items[]` | 두 항목이 같은 칸을 차지할 수 없다(그래서 `units`개까지). 보낸 순서대로 저장한다 |
| `items[].id` | 1~64자의 `A–Z a–z 0–9 _ -`, 랙 안에서 한 번만 |
| `items[].u` | 항목이 차지하는 가장 낮은 칸(1이 맨 아래), 정수 |
| `items[].height` | 차지하는 칸 수, 정수 1~8. `u + height − 1`이 `units`를 넘을 수 없다 |
| `items[].kind` | `node` · `device` · `text`, 그리고 그 종류의 필드 하나: `node`(클러스터 노드 ID, 1~64자, 제어 문자 없이 한 줄), `mac`(6바이트 MAC — `net.ParseMAC`이 읽는 어떤 꼴이든), `text`(1~64자, 제어 문자 없이 한 줄) |

**정규화:** 문서는 정리해서 저장하고 그대로 답한다 — 문자열은 앞뒤 공백을 지우고, MAC은 소문자 콜론 꼴로, 종류가 쓰지 않는 필드(`text` 항목의 `mac` 등)와 모르는 필드는 버린다. 지운 랙은 `{"name": "", "units": <보낸 값, 없으면 1>, "deleted": true, "items": []}`로 저장한다 — 이름과 항목은 읽지 않고 버리며(검사하지 않음), `units`는 보냈으면 검사한다.

### GET /api/v1/network/racks
이 노드가 가진 모든 랙을 `id` 순으로, 지운 표시까지 답한다.

**Response (200):**
```json
{ "success": true, "data": { "racks": [ { "id": "main-1", "doc": { "name": "Main rack", "units": 12, "deleted": false, "items": [] }, "updated_at": "2026-11-22T10:00:00.000Z" } ] } }
```
- 랙이 없으면 `[]`. `doc`은 문자열이 아니라 객체다.
- 읽을 수 없는 행은 건너뛴다(로그 `component=lanscan`).

**에러:** `500 DB_ERROR`

### PUT /api/v1/network/racks/:id
랙 하나를 쓴다.

**Request:**
```json
{ "doc": { "name": "Main rack", "units": 12, "deleted": false, "items": [] }, "updated_at": "2026-11-22T10:00:00.000Z" }
```
- `:id`: 1~64자의 `A–Z a–z 0–9 _ -`.
- `updated_at`: 화면이 랙을 쓴 때, RFC 3339. **보낸 그대로** 저장한다 — 한 랙을 여러 노드에 쓸 때 노드들이 같은 시각을 갖게.
- 본문은 64 KiB(65536바이트)까지. 규칙이 허용하는 가장 가득 찬 랙(1칸 항목 60개, `id`와 `text`가 모두 최대 길이)이 한글로 약 19 KB다.
- 그 시각이 저장된 랙의 `updated_at`보다 **이르면** 아무것도 바꾸지 않고 저장된 랙으로 `200`을 답한다(같은 시각은 쓴다). 시각은 글자가 아니라 시점으로 비교한다(`+09:00`과 `Z`처럼 다르게 쓴 같은 시점은 같다).
- 랙을 바꾼 쓰기는 같은 트랜잭션에서, 지운 표시 중 `updated_at`이 **이 노드의 시계**보다 30일 넘게 앞선 것을 지운다(정확히 30일은 남긴다). 쓰기의 `updated_at`으로 재지 않는다 — 그것은 보낸 기기의 시계가 말하는 값이라, 시계가 몇 달 앞선 기기의 쓰기가 방금 지운 랙의 표시까지 지우게 된다. `updated_at`이 노드 시계보다 뒤인 표시는 남는다. 지우지 않은 랙은 오래돼도 지우지 않는다.
- 지우지 않은 랙은 노드에 32개까지.

**Response (200):** 저장된 랙(`racks[]` 한 항목과 같은 모양) — 이른 쓰기였으면 저장되어 있던 랙.

**에러:** 거부되면 아무것도 쓰지 않는다. 아래 순서로 검사해 처음 걸린 것을 답한다.
- `400 LAN_RACK_INVALID` — `details.field`:
  - `id` — `:id`가 위 꼴이 아님
  - `doc` — 본문이 64 KiB를 넘음(읽지 않는다)
  - `updated_at` — 없음, 빈 값, RFC 3339가 아님(시간대 없는 시각 포함)
  - `doc` — `doc`이 없거나 `null`
  - `name` — 앞뒤 공백을 지운 뒤 비었거나 64자를 넘거나 제어 문자가 있음(지운 랙은 검사하지 않음)
  - `units` — 정수 1~60이 아님(없음 포함, 지운 랙은 없으면 1)
  - `items` — 항목 `id`가 위 꼴이 아님 · 항목 `id`를 두 번 씀 · `u`가 1보다 작거나 정수가 아님 · `height`가 정수 1~8이 아님 · 항목이 `units` 위로 넘침 · `kind`가 `node`·`device`·`text`가 아님 · `node` 항목의 `node`가 비었거나 64자를 넘거나 제어 문자가 있음 · `device` 항목의 `mac`이 6바이트 MAC이 아님 · `text` 항목의 `text`가 비었거나 64자를 넘거나 제어 문자가 있음 · 두 항목이 같은 칸. 어느 항목의 무엇인지는 `message`(영어)에만 있다
  - `racks` — 이 쓰기로 지우지 않은 랙이 32개를 넘게 됨. 지운 표시는 세지 않으며, 있는 랙을 고치거나 지우는 쓰기와 무시되는 이른 쓰기는 걸리지 않는다
- `400 INVALID_REQUEST` — 본문이 JSON이 아니거나 필드 타입이 틀림(`"units": "12"`, `"doc": "…"` 등). 본문 크기 다음, `updated_at` 앞에서 검사한다. 숫자이지만 정수가 아닌 값(`1.5`)은 그 필드의 `LAN_RACK_INVALID`
- `500 DB_ERROR`

0.91.0보다 오래된 노드는 기기·주기 경로에 `404`로 답하고, 그 `GET`에는 `devices`·`conflicts`·`schedules`·`ports_at`·`scheduled`가 없다. 0.92.0보다 오래된 노드는 `wake`에 `404`로 답하고, `devices[]`에 `watch`가 없으며 `PUT`의 `watch`를 무시한다. 0.93.0보다 오래된 노드는 랙 경로에 `404`로 답한다.

---

## 터미널 — 세션 목록 API

### GET /api/v1/terminal/sessions
현재 사용자가 소유한 영속 PTY 세션 목록 (v0.19.0+). 서버는 연결이 끊겨도 세션과 스크롤백을 유지하므로, 이 목록으로 기존 세션에 재접속(reattach)할 수 있습니다. `/ws/terminal`에 `?session_id=<id>`로 재접속하면 스크롤백이 재생됩니다.

- **인증 필요**: 예

**Response (200):**
```json
{
  "success": true,
  "data": {
    "sessions": [
      { "session_id": "string", "last_use": "2026-06-03T10:00:00Z", "attached": false, "reader_count": 0 }
    ]
  }
}
```

| 필드 | 타입 | 설명 |
|------|------|------|
| `session_id` | string | 세션 식별자 (재접속에 사용) |
| `last_use` | string | 마지막 사용 시각 |
| `attached` | boolean | 현재 연결된 리더가 있는지 |
| `reader_count` | number | 연결된 리더 수 |

---

## 알림 — Webhook 채널 (v0.25.0+)

`POST /api/v1/alerts/channels`·`PUT /api/v1/alerts/channels/:id`의 `type`에 기존 `discord`/`telegram`에 더해 **`webhook`**(Slack/Mattermost 호환)이 추가되었습니다. `config`는 `{"webhook_url":"https://…"}` 형식이며, 임의의 http(s) 대상이 허용됩니다(홈랩 수신기 대응). webhook 채널은 JSON 본문에 Slack 호환 `text` 필드 + 구조화 필드(`title`, `message`, `severity`, `source:"SFPanel"`, `timestamp`)를 POST합니다. 채널 라우트 자체는 기존과 동일(아래 요약 표 참조)하며 `type` 검증과 페이로드만 확장되었습니다.

---

## 알림 연결 API (`/api/v1/alerts/connection`)

패널이 스스로 보내는 알림이 가는 곳: Telegram 대화방, Discord 웹훅, 또는 다른 웹훅 하나. 클러스터에 하나, 클러스터에 속하지 않은 패널에 하나입니다. 직접 만든 규칙과 그 채널(`/alerts/rules`, `/alerts/channels`)은 따로입니다 — 그쪽은 서버마다 자기 것이고 스스로 보냅니다.

- **인증 필요**: 예 (모두). 매니저에만 있습니다(에이전트는 `404`).
- `GET`은 받은 매니저가 자기 복제 상태에서 답하므로 리더가 없어도 됩니다. 나머지는 리더가 합니다: 실제로 보낼 서버가 시험도 해야 하기 때문입니다. 다른 매니저가 받으면 리더로 넘깁니다. `?node=`는 붙이지 않습니다.
- **토큰과 웹훅 주소는 들어가기만 합니다.** 어떤 답에도 끝 네 글자(`secret_tail`)만 나오고, 로그와 감사 기록에는 나오지 않습니다.
- 서비스가 거절한 이유는 우리 말(`details.reason`)로 바꿔 답합니다. Telegram의 401도 `400`입니다 — 웹은 401을 자기 세션이 끝난 것으로 읽습니다.
- 본문은 64 KiB까지입니다(넘으면 핸들러 전에 `413`).
- 저장되는 곳과 클러스터를 만들고 떠날 때 옮겨지는 것은 `docs/specs/cluster-ops.md`의 "The alert connection".

### 연결의 모양

`POST …/telegram`을 뺀 모든 라우트가 지금의 연결로 답합니다.

```json
{
  "success": true,
  "data": {
    "connected": true,
    "kind": "telegram",
    "name": "alpha_alerts_bot",
    "chat": "서버 알림",
    "secret_tail": "5f1c",
    "base_url": "https://192.0.2.10:3628",
    "lang": "ko",
    "off": ["share_down"],
    "done_after_min": 10,
    "updated_at": "2026-12-25T09:00:00Z",
    "updated_by": "admin",
    "last_sent_at": "2026-12-25T09:00:00Z",
    "failure": null,
    "managers": 3,
    "sender": "alpha-node"
  }
}
```

연결이 없으면 `{ "connected": false, "managers": 3, "sender": "alpha-node" }`뿐입니다.

| 필드 | 설명 |
|------|------|
| `kind` | `telegram` · `discord` · `webhook` |
| `name` | 봇의 사용자 이름(`@` 없이). Telegram이 아니면 `""` |
| `chat` | 대화방 이름, 이름을 모르면 대화방 ID. Telegram이 아니면 `""` |
| `secret_tail` | 봇 토큰이나 웹훅 주소의 끝 네 글자 |
| `base_url` | 메시지의 링크에 쓰는 패널 주소. `""`이면 링크가 없음 |
| `off` | 끈 종류. 목록에 없는 종류는 보냄. 문제의 kind와 세션의 `session_asks`(승인·질문·오류·확인)·`session_done`(끝남) |
| `done_after_min` | 세션이 끝났다고 알리는 기준: 2 · 10 · 30분 이상 일했을 때 |
| `last_sent_at` | 메시지가 마지막으로 나간 때(시험 메시지 포함). 없으면 `null` |
| `failure` | 알림이 나가지 못하는 이유와 언제부터인지 `{ "reason", "since" }`, 나가고 있으면 `null`. `reason`은 아래 표의 것 |
| `managers` | 매니저 수. 과반을 잃으면 리더가 없어 알림도 멈춤. 클러스터가 아니면 1 |
| `sender` | 지금 보내는 서버(리더)의 이름. 리더가 없거나 그 리더가 보내기를 맡지 않았으면 `""`, 클러스터가 아니면 이 서버 |
| `leader` | 리더인데 보내지 않는 서버의 이름. 그럴 때만 있음: 막 뽑혔거나(30초 안에 맡음), 알림을 보낼 줄 모르는 낮은 버전 |

### GET /api/v1/alerts/connection
지금의 연결.

### PUT /api/v1/alerts/connection
연결합니다. 있던 연결은 바뀝니다. 토큰을 확인하고, 진짜 알림과 같은 길로 시험 메시지를 보내고(버튼은 `<base_url>/settings?tab=alerts`), **서비스가 그것을 받았을 때만 저장합니다.** 거절되면 있던 연결이 그대로 남습니다.

**Request Body:**
```json
{
  "kind": "telegram",
  "bot_token": "<봇 토큰>",
  "chat_id": "-1001234567890",
  "chat_title": "서버 알림",
  "url": "",
  "base_url": "https://192.0.2.10:3628",
  "lang": "ko",
  "off": [],
  "done_after_min": 10
}
```

| 필드 | 설명 |
|------|------|
| `bot_token`, `chat_id`, `chat_title` | Telegram일 때. `chat_id`는 숫자 ID나 공개 채널의 `@이름` |
| `url` | Discord(`https://discord.com/api/webhooks/…`)나 웹훅(http·https)일 때 |
| `base_url` | `http(s)://호스트[:포트]`만. 경로·쿼리·사용자 정보가 있거나 호스트가 IP 주소도 이름도 아니면(`:` 자리에 `;`을 친 것 등) 거절(`link`). 비우면 링크 없는 메시지 |
| `lang` | `ko` · `en` (없으면 `en`) |
| `off` | 끌 종류. 이 버전이 모르는 종류도 받아 둠 |
| `done_after_min` | 2 · 10 · 30 (없으면 10) |

- 답에 나오지 않는 값은 되돌려 보낼 수 없으므로, **비워 둔 토큰·웹훅 주소·대화방은 같은 종류로 저장된 것을 씁니다.**
- 같은 봇의 같은 대화방(토큰만 새로 만든 것 포함)이나 같은 웹훅이면 이미 보낸 것을 다시 보내지 않습니다. 다른 곳이면 지금 열려 있는 것부터 알립니다.
- 그룹이 슈퍼그룹이 되어 ID가 바뀌었으면 새 ID로 보내고 새 ID를 저장합니다.

### PATCH /api/v1/alerts/connection
`base_url`, `lang`, `off`, `done_after_min` 중 보낸 것만 바꿉니다. 시험 메시지는 보내지 않습니다.

### DELETE /api/v1/alerts/connection
연결을 끊습니다. 없어도 `200`입니다. 처음 연결한 때만 남습니다(다시 이었을 때 그사이의 문제를 알리기 위해서).

### POST /api/v1/alerts/connection/test
저장된 연결로 시험 메시지를 보냅니다. 받아들여지면 `last_sent_at`이 바뀌고 `failure`가 지워집니다. 거절되면 이유로 답하고 아무것도 바꾸지 않습니다.

### POST /api/v1/alerts/connection/telegram
토큰이 어느 봇의 것인지와 그 봇이 쓸 수 있는 대화방. 아무것도 저장하지 않습니다. 본문 `{ "bot_token": "…" }`의 토큰을 비우면 저장된 것을 씁니다.

**Response (200):**
```json
{
  "success": true,
  "data": {
    "bot": "alpha_alerts_bot",
    "chats": [{ "id": "-1001234567890", "title": "서버 알림", "type": "supergroup" }]
  }
}
```

`chats`는 지난 하루 안에 누가 봇에게 말했거나 봇이 들어간 대화방이고(`type`: `private` · `group` · `supergroup` · `channel`), 최근 것이 먼저입니다. 봇이 쫓겨나거나 차단된 곳은 빠집니다. 오간 말은 읽지 않고 버리고, 봇을 쓰는 다른 프로그램에서 메시지를 빼앗지 않습니다(`offset` 없이 읽음).

아직 없으면 `[]`입니다. 봇에게 아무 말이나 보낸 뒤 다시 부릅니다. 그룹에서는 봇에게 `/`로 시작하는 말만 보이므로 `/start`를 보내거나 봇을 다시 초대합니다. 계속 `[]`이면 봇의 메시지를 읽는 다른 프로그램이 먼저 가져간 것일 수 있습니다: Telegram은 이것을 알려 주지 않으므로 대화방 ID를 직접 넣습니다.

### 알림 연결 오류 코드

| 코드 | HTTP 상태 | details | 의미 |
|------|-----------|---------|------|
| `ALERT_CONNECTION_REFUSED` | 400 | `reason`, `busy`면 `bot` | 고쳐야 할 것이 있음. `token`(그런 봇이 없거나 토큰이 바뀜), `chat`(봇이 모르는 대화방), `blocked`(봇이 차단됐거나 쓸 권한이 없음), `link`(`base_url`이 주소가 아님), `busy`(다른 프로그램이 이 봇의 메시지를 받고 있어 대화방을 찾을 수 없음 — `bot`은 봇 이름, 대화방 ID를 직접 넣으면 됨), `url`(웹훅 주소가 아니거나 거기서 받지 않음) |
| `ALERT_CONNECTION_UNREACHABLE` | 502 | `reason`, 알면 `retry_after`(초) | 지금 보낼 수 없음. `network`(답이 없거나 그 서비스의 답이 아님), `rate`(너무 많이 보냄), `other` |
| `ALERT_NOT_CONNECTED` | 409 | — | `PATCH`·`…/test`인데 연결이 없음(다른 창에서 끊음). `404`가 아닌 이유: 이 라우트가 없는 옛 버전의 리더가 `404 NOT_FOUND`로 답함 |
| `CLUSTER_NOT_RUNNING` | 409 | — | 클러스터 멤버인데 클러스터가 켜지지 않음. 이 서버의 표에 대신 저장하지 않음. `GET`도 같음 |
| `INVALID_VALUE` | 400 | — | `kind`·`lang`·`off`·`done_after_min`이 정해진 값이 아님 |
| `INVALID_BODY` | 400 | — | 읽을 수 없는 본문 |
| `INTERNAL_ERROR` | 503 | — | 리더가 없거나, 막 뽑힌 리더가 따라잡는 중. 아무것도 보내지 않음 |
| `INTERNAL_ERROR` | 500 | — | 저장된 연결을 읽거나 쓰지 못함 |

### 웹훅이 받는 본문

규칙의 웹훅 채널이 보내는 것과 같은 필드에 `link`와 `silent`를 더한 JSON입니다. 2xx가 아니면(리디렉션 포함) 받지 않은 것으로 봅니다.

```json
{
  "text": "컨테이너가 비정상 종료했어요 · `web`\n열기: https://192.0.2.10:3628/…",
  "title": "SFPanel",
  "message": "컨테이너가 비정상 종료했어요 · `web`",
  "severity": "warning",
  "source": "SFPanel",
  "timestamp": "2026-12-25T09:00:00Z",
  "link": "https://192.0.2.10:3628/…",
  "silent": false
}
```

이름은 `` ` `` 사이에 옵니다. `severity`는 소리 없는 메시지면 `info`, 아니면 `warning`.

---

## WebSocket API

모든 WebSocket 엔드포인트는 쿼리 파라미터 `?token=<JWT>`로 인증합니다.

### WS /ws/metrics
시스템 메트릭 실시간 스트리밍 (2초 간격).

- **인증**: 쿼리 파라미터 `token`
- **URL 예시**: `ws://host:3628/ws/metrics?token=<JWT>`

**서버 -> 클라이언트 메시지 (JSON):**
```json
{
  "cpu": 23.5,
  "mem_total": 8388608000,
  "mem_used": 4194304000,
  "mem_percent": 50.0,
  "swap_total": 2147483648,
  "swap_used": 0,
  "swap_percent": 0.0,
  "disk_total": 107374182400,
  "disk_used": 53687091200,
  "disk_percent": 50.0,
  "net_bytes_sent": 1234567,
  "net_bytes_recv": 7654321,
  "timestamp": 1740000000000
}
```

---

### WS /ws/docker/containers/:id/logs
컨테이너 로그 실시간 스트리밍.

- **인증**: 쿼리 파라미터 `token`
- **URL 예시**: `ws://host:3628/ws/docker/containers/abc123/logs?token=<JWT>`
- **Docker**: 소켓이 없으면 업그레이드 전에 `503 DOCKER_UNAVAILABLE`

**서버 -> 클라이언트 메시지:** 텍스트 메시지 (각 줄이 개별 메시지, 개행 포함)

---

### WS /ws/docker/containers/:id/exec
컨테이너 내부 인터랙티브 쉘 (`/bin/sh`).

- **인증**: 쿼리 파라미터 `token`
- **URL 예시**: `ws://host:3628/ws/docker/containers/abc123/exec?token=<JWT>`
- **Docker**: 소켓이 없으면 업그레이드 전에 `503 DOCKER_UNAVAILABLE`

**클라이언트 -> 서버:**
- 일반 텍스트: 쉘 stdin으로 전달
- JSON 리사이즈: `{"type": "resize", "cols": 80, "rows": 24}`

**서버 -> 클라이언트:** 텍스트 메시지 (쉘 stdout/stderr)

---

### WS /ws/logs
시스템 로그 실시간 스트리밍 (`tail -n 0 -F`). 연결한 뒤에 쓰인 줄만 보내므로, 그 전의 줄은 연결된 다음 `/api/v1/logs/read`로 읽습니다.

- **인증**: 쿼리 파라미터 `token`
- **URL 예시**: `ws://host:3628/ws/logs?token=<JWT>&source=syslog`

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 설명 |
|----------|------|------|------|
| `token` | string | 예 | JWT 토큰 |
| `source` | string | 예 | 로그 소스 ID (`syslog`, `auth`, `kern` 등) |

**서버 -> 클라이언트:** 텍스트 메시지 (새 로그 줄)

---

### WS /ws/terminal
서버 호스트 터미널 (PTY) 세션. 재연결 시 스크롤백 버퍼(256 KB) 재생.

- **인증**: 쿼리 파라미터 `token`
- **URL 예시**: `ws://host:3628/ws/terminal?token=<JWT>&session_id=default`

**Query Parameters:**
| 파라미터 | 타입 | 필수 | 기본값 | 설명 |
|----------|------|------|--------|------|
| `token` | string | 예 | - | JWT 토큰 |
| `session_id` | string | 아니오 | `"default"` | 세션 식별자 (같은 ID로 재연결 가능) |

**클라이언트 -> 서버:**
- 바이너리/텍스트: 쉘 stdin으로 전달
- JSON 리사이즈 (TextMessage): `{"type": "resize", "cols": 80, "rows": 24}`

**서버 -> 클라이언트:** 바이너리 메시지 (쉘 출력). 재연결 시 스크롤백 히스토리가 먼저 전송됨.

**세션 관리:**
- 세션은 `session_id`로 식별되며, 같은 ID로 재연결하면 기존 PTY 세션 유지
- 유휴 세션은 `terminal_timeout` 설정값(기본 30분)에 따라 자동 정리
- `terminal_timeout`이 `"0"`이면 자동 정리 비활성화

---

## 전체 엔드포인트 요약

`internal/api/router.go` 기준 등록 라우트 총 320개 (REST/SSE 312 + WebSocket 8, v0.78.0). 이 외에 SSE 스트리밍 엔드포인트는 REST 숫자에 포함됩니다. Docker 소켓이 없으면 `/api/v1/docker/*` 라우트는 `503 DOCKER_UNAVAILABLE`로 답합니다 (v0.78.9 전에는 등록되지 않았음). 실제 등록 라우트는 서버 시작 로그 또는 `internal/api/router.go`에서 확인.

인증 열의 `내부`는 운영자의 세션이 아니라 노드 간 서명(`X-SFPanel-Internal-Proxy-V2`)이 있는 요청만 받는 라우트입니다.

### 인증/설정 (18개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/health` | X | 헬스체크 |
| POST | `/api/v1/auth/login` | X | 로그인 (refresh + CSRF 쿠키 발급, v0.13.3+; recovery_code 로그인 v0.34.0+) |
| GET | `/api/v1/auth/setup-status` | X | 셋업 필요 여부 |
| POST | `/api/v1/auth/setup` | X | 초기 관리자 생성 |
| POST | `/api/v1/auth/refresh` | X | 액세스 토큰 갱신 (쿠키 우선, body fallback) |
| POST | `/api/v1/auth/logout` | O | 로그아웃 — 쿠키 만료 + 이 로그인 종료(액세스 토큰·열린 WebSocket 포함) |
| GET | `/api/v1/auth/sessions` | O | 이 매니저에 로그인한 기기 목록: `id`, `user_agent`, `ip`, `signed_in_at`(이전 로그인은 없음), `last_seen_at`, `current` |
| DELETE | `/api/v1/auth/sessions/:id` | O | 한 기기 로그아웃 (없으면 404 `NOT_FOUND`) |
| DELETE | `/api/v1/auth/sessions` | O | 요청한 기기만 남기고 모두 로그아웃 |
| GET | `/api/v1/auth/2fa/status` | O | 2FA 상태 확인 |
| POST | `/api/v1/auth/2fa/setup` | O | 2FA 시크릿 생성 |
| POST | `/api/v1/auth/2fa/verify` | O | 2FA 활성화 |
| DELETE | `/api/v1/auth/2fa` | O | 2FA 비활성화 (비밀번호 + 현재 TOTP, v0.38.0) |
| POST | `/api/v1/auth/2fa/recovery` | O | 2FA 복구 코드 생성 (v0.34.0+) |
| POST | `/api/v1/auth/2fa/recovery/take` | 내부 | 매니저끼리: 리더가 복구 코드 하나를 목록에서 지운다 |
| GET | `/api/v1/auth/2fa/recovery/status` | O | 복구 코드 존재/잔여 수 조회 (v0.34.0+) |
| POST | `/api/v1/auth/change-password` | O | 비밀번호 변경 |
| POST | `/api/v1/auth/reset-password` | O (CLI만) | 현재 비밀번호 없이 재설정 — `sudo sfpanel reset-password` (v0.93.1+) |
| POST | `/api/v1/auth/ws-ticket` | O | WebSocket 단발성 ticket 발급 (v0.13.2+) |
| GET | `/api/v1/settings` | O | 설정 조회 |
| PUT | `/api/v1/settings` | O | 설정 업데이트 |

**v0.13.3 보안 흐름**:
- 로그인 성공 시 `sfpanel_refresh`(HttpOnly + Secure + SameSite=Strict, Path=`/api/v1/auth`)와 `sfpanel_csrf`(JS-readable) 쿠키가 함께 발급됩니다.
- 모든 POST/PUT/PATCH/DELETE 요청에 `X-CSRF-Token: <sfpanel_csrf 값>` 헤더 필수 (`CSRFProtect` 미들웨어가 검증). 로그인/Setup/Refresh 경로 및 mTLS 클러스터 프록시는 자동 면제.
- WebSocket 인증은 `/auth/ws-ticket`에서 60초짜리 ticket을 받아 `?ticket=` 쿼리로 사용. 레거시 `?token=` JWT 경로는 한 릴리스(v0.14.0까지) 호환성 유지.

### 시스템 (30개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/system/info` | O | 시스템 정보 + 메트릭 + 버전 |
| GET | `/api/v1/system/metrics-history` | O | 24시간 메트릭 히스토리 |
| GET | `/api/v1/system/overview` | O | 대시보드 통합 엔드포인트 |
| GET | `/api/v1/system/guests` | O | Proxmox VE 가상 머신·LXC 목록 (Proxmox가 아니면 `[]`, `pvesh` 실패는 500 `PVE_GUESTS_ERROR`) |
| GET | `/api/v1/system/portmap` | O | 포트 맵 (UFW+Docker DNAT+프로세스 통합) |
| GET | `/api/v1/system/update-check` | O | 업데이트 확인 |
| POST | `/api/v1/system/update` | O | 업데이트 실행 (SSE) |
| POST | `/api/v1/system/backup` | O | 시스템 백업 다운로드 |
| POST | `/api/v1/system/restore` | O | 시스템 백업 복원 |
| GET | `/api/v1/system/backup/schedule` | O | 예약 백업 설정 + 아카이브 목록 (v0.26.0+) |
| PUT | `/api/v1/system/backup/schedule` | O | 예약 백업 설정 변경 (v0.26.0+) |
| POST | `/api/v1/system/backup/schedule/run` | O | 즉시 백업 실행 (v0.26.0+) |
| GET | `/api/v1/system/backup/files/download` | O | 백업 아카이브 다운로드 (v0.26.0+) |
| DELETE | `/api/v1/system/backup/files` | O | 백업 아카이브 삭제 (v0.26.0+) |
| GET | `/api/v1/system/tuning` | O | 시스템 튜닝 상태 조회 |
| POST | `/api/v1/system/tuning/apply` | O | 시스템 튜닝 적용 |
| POST | `/api/v1/system/tuning/confirm` | O | 시스템 튜닝 확인 |
| POST | `/api/v1/system/tuning/reset` | O | 시스템 튜닝 초기화 |
| GET | `/api/v1/system/processes` | O | 상위 10 프로세스 |
| GET | `/api/v1/system/processes/list` | O | 전체 프로세스 목록 |
| POST | `/api/v1/system/processes/:pid/kill` | O | 프로세스 시그널 전송 (STOP/CONT 포함, v0.20.0+) |
| POST | `/api/v1/system/processes/:pid/renice` | O | 프로세스 nice 값 변경 (v0.20.0+) |
| GET | `/api/v1/system/services` | O | Systemd 서비스 목록 |
| GET | `/api/v1/system/services/:name/logs` | O | 서비스 로그 조회 |
| GET | `/api/v1/system/services/:name/deps` | O | 서비스 의존성 조회 |
| POST | `/api/v1/system/services/:name/start` | O | 서비스 시작. 시작·중지·재시작은 1.5초 뒤의 `active_state`·`sub_state`와, 멈춘 것을 다시 켤 수 있는 유닛 `triggered_by`를 함께 답한다 (v0.113.0+) |
| POST | `/api/v1/system/services/:name/stop` | O | 서비스 중지 |
| POST | `/api/v1/system/services/:name/restart` | O | 서비스 재시작 |
| POST | `/api/v1/system/services/:name/enable` | O | 서비스 활성화 |
| POST | `/api/v1/system/services/:name/disable` | O | 서비스 비활성화 |
| POST | `/api/v1/system/become-manager` | 내부 | 에이전트 전용 — 리더가 부르는 승격의 에이전트 쪽 절반 |

### 감사 로그 (2개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/audit/logs` | O | 감사 로그 목록 |
| DELETE | `/api/v1/audit/logs` | O | 감사 로그 전체 삭제 |

### 파일 관리 (18개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/files` | O | 디렉토리 목록 |
| GET | `/api/v1/files/read` | O | 파일 읽기 |
| POST | `/api/v1/files/write` | O | 파일 쓰기 |
| POST | `/api/v1/files/mkdir` | O | 디렉토리 생성 |
| DELETE | `/api/v1/files` | O | 파일/디렉토리 삭제 (휴지통 경유) |
| POST | `/api/v1/files/rename` | O | 이름 변경/이동 |
| POST | `/api/v1/files/copy` | O | 파일/디렉토리 트리 복사 (v0.21.0+) |
| GET | `/api/v1/files/search` | O | 재귀 이름 검색 (v0.21.0+) |
| GET | `/api/v1/files/download` | O | 파일 다운로드 |
| POST | `/api/v1/files/upload` | O | 파일 업로드 |
| POST | `/api/v1/files/chmod` | O | 권한 변경 |
| POST | `/api/v1/files/chown` | O | 소유자 변경 |
| POST | `/api/v1/files/archive` | O | 압축 생성 |
| POST | `/api/v1/files/extract` | O | 압축 해제 |
| GET | `/api/v1/files/thumbnail` | O | 이미지 썸네일 (v0.66.0+) |
| GET | `/api/v1/files/trash` | O | 휴지통 목록 |
| POST | `/api/v1/files/trash/restore` | O | 휴지통 복원 |
| DELETE | `/api/v1/files/trash` | O | 휴지통 비우기 |

### 그 밖의 라우트

문서화가 밀려 있던 것들. 각 절의 상세 설명은 아직 없고, 형태만 기록합니다.

| 메서드 | 경로 | 설명 |
|--------|------|------|
| GET | `/api/v1/appstore/status` | 앱스토어 카탈로그 동기화 상태 |
| POST | `/api/v1/cron/:id/run` | cron 작업 즉시 실행 |
| GET | `/api/v1/cron/logs` | cron 실행 로그 |
| GET | `/api/v1/cron/runs` | O | cron이 root 명령을 마지막으로 시작한 때(`runs`, 최근 8일)와 이 서버에서 만든 systemd 타이머(`timers`: 파일이 `/etc/systemd/system`에 있는 것, 마지막·다음 실행과 결과). `readable: false`면 실행 기록이 없는 서버다. cron은 시작만 기록하므로 성공 여부는 답하지 않는다 (v0.113.0+) |
| GET | `/api/v1/docker/events/recent` | 최근 컨테이너 이벤트(observability). 꺼져 있으면 빈 배열 |
| GET | `/api/v1/system/services/:name/cat` | systemd 유닛 파일 원문 |
| GET | `/api/v1/terminal/info` | 터미널 세션이 쓸 셸·홈·사용자 정보 |
| POST | `/api/v1/network/apply/confirm` | netplan 적용 확정(60초 자동 되돌리기 취소) (v0.69.0+) |
| GET | `/api/v1/network/apply/status` | 확정 대기 중인 적용이 있는지 (v0.69.0+) |
| POST | `/api/v1/system/restore/file` | 서버에 이미 있는 백업 아카이브로 복원. Body: `{ name }` (v0.70.0+) |

### Cron (4개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/cron` | O | cron 작업 목록 |
| POST | `/api/v1/cron` | O | cron 작업 생성 |
| PUT | `/api/v1/cron/:id` | O | cron 작업 수정 |
| DELETE | `/api/v1/cron/:id` | O | cron 작업 삭제 |

### 로그 (4개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/logs/sources` | O | 로그 소스 목록 |
| GET | `/api/v1/logs/read` | O | 로그 읽기 |
| POST | `/api/v1/logs/custom-sources` | O | 커스텀 로그 소스 추가 |
| DELETE | `/api/v1/logs/custom-sources/:id` | O | 커스텀 로그 소스 삭제 |

### 네트워크 (15개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/network/status` | O | 네트워크 통합 상태 |
| GET | `/api/v1/network/capabilities` | O | 네트워크를 바꿀 수 있는지 (netplan만, Proxmox VE 제외) |
| GET | `/api/v1/network/interfaces` | O | 네트워크 인터페이스 목록 |
| GET | `/api/v1/network/interfaces/:name` | O | 인터페이스 상세 |
| PUT | `/api/v1/network/interfaces/:name` | O | 인터페이스 설정 변경 |
| POST | `/api/v1/network/apply` | O | Netplan 적용. 60초 안에 확정하지 않으면 되돌린다(패널이 재시작되거나 호스트가 재부팅돼도, v0.114.1+). `apply_error`가 있으면 netplan이 오류를 냈다는 뜻이고, 이때도 되돌리기는 걸려 있다 |
| GET | `/api/v1/network/dns` | O | DNS 설정 조회 |
| PUT | `/api/v1/network/dns` | O | DNS 설정 변경 |
| GET | `/api/v1/network/routes` | O | 라우팅 테이블 조회 |
| GET | `/api/v1/network/bonds` | O | 본딩 목록 |
| POST | `/api/v1/network/bonds` | O | 본딩 생성 |
| DELETE | `/api/v1/network/bonds/:name` | O | 본딩 삭제 |
| GET | `/api/v1/network/scan` | O | LAN 스캔: 스캔할 수 있는 망, 진행 상태, 저장된 결과 |
| POST | `/api/v1/network/scan` | O | LAN 스캔 시작 (nmap, 노드당 하나) |
| DELETE | `/api/v1/network/scan` | O | 진행 중인 LAN 스캔 중지 |
| PUT | `/api/v1/network/scan/schedule` | O | 망별 주기 스캔 설정 |
| PUT | `/api/v1/network/devices/:mac` | O | 기기 이름표·지켜보기 |
| POST | `/api/v1/network/devices/:mac/ack` | O | 새 기기 표시 확인 |
| DELETE | `/api/v1/network/devices/:mac` | O | 기기 잊기 |
| POST | `/api/v1/network/devices/:mac/wake` | O | Wake-on-LAN (대장에 있는 기기, 스캔 가능한 망) |
| GET | `/api/v1/network/racks` | O | 이 노드가 가진 랙(지운 표시 포함) |
| PUT | `/api/v1/network/racks/:id` | O | 랙 쓰기 (이른 `updated_at`은 무시) |

### WireGuard VPN (14개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/network/wireguard/status` | O | WireGuard 설치 상태 확인 |
| POST | `/api/v1/network/wireguard/install` | O | WireGuard 설치 (일부 저장소만 받지 못하면 계속하고 `warnings`로 알림) |
| GET | `/api/v1/network/wireguard/interfaces` | O | WireGuard 인터페이스 목록. 인터페이스마다 부팅 시 시작 여부 `autostart`(모르면 없음) |
| GET | `/api/v1/network/wireguard/interfaces/:name` | O | WireGuard 인터페이스 상세 |
| POST | `/api/v1/network/wireguard/interfaces/:name/up` | O | WireGuard 인터페이스 활성화 |
| POST | `/api/v1/network/wireguard/interfaces/:name/down` | O | WireGuard 인터페이스 비활성화 |
| POST | `/api/v1/network/wireguard/configs` | O | WireGuard 설정 파일 생성 |
| GET | `/api/v1/network/wireguard/configs/:name` | O | WireGuard 설정 파일 조회 |
| PUT | `/api/v1/network/wireguard/configs/:name` | O | WireGuard 설정 파일 수정 |
| DELETE | `/api/v1/network/wireguard/configs/:name` | O | WireGuard 설정 파일 삭제 |
| POST | `/api/v1/network/wireguard/keypair` | O | 키페어 생성 (v0.28.0+) |
| POST | `/api/v1/network/wireguard/configs/:name/peers` | O | 피어 추가 (v0.28.0+) |
| DELETE | `/api/v1/network/wireguard/configs/:name/peers` | O | 피어 삭제 (`?public_key=`, v0.28.0+) |
| POST | `/api/v1/network/wireguard/configs/:name/autostart` | O | 부팅 자동 시작 토글 (v0.28.0+) |

### Tailscale VPN (8개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/network/tailscale/status` | O | Tailscale 상태 확인 |
| POST | `/api/v1/network/tailscale/install` | O | Tailscale 설치 |
| POST | `/api/v1/network/tailscale/up` | O | Tailscale 연결. `/etc/resolv.conf`를 아무것도 관리하지 않는 호스트(Proxmox VE 등)에서는 `--accept-dns=false`, 출구 노드는 항상 `--exit-node-allow-lan-access=true` |
| POST | `/api/v1/network/tailscale/down` | O | Tailscale 연결 해제 |
| POST | `/api/v1/network/tailscale/logout` | O | Tailscale 로그아웃 |
| GET | `/api/v1/network/tailscale/peers` | O | Tailscale 피어 목록 |
| PUT | `/api/v1/network/tailscale/preferences` | O | Tailscale 설정 변경. 출구 노드는 `--exit-node-allow-lan-access=true`와 함께. `accept_routes: true`는 피어의 경로가 이 호스트가 직접 붙은 네트워크와 겹치면 `TAILSCALE_ROUTE_OVERLAP`(409, `details.prefix`·`details.peer`) — `?force=true`로 확인 |

### 디스크 (11개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/disks/overview` | O | 디스크 목록. 디스크마다 `pttype`(`gpt`/`dos`, 파티션 테이블이 없으면 빈 문자열, v0.78.12+). 파티션마다 `parttype`(GPT 유형 GUID, MBR이면 `0x83` 꼴)·`parttypename`·`uuid`, 파일시스템 레이블이 있으면 `label`(`"backup"`; 없으면 필드 없음, lsblk의 `null`은 보내지 않음), 부팅 파티션(EFI System·BIOS boot, PVE에서는 `/etc/kernel/proxmox-boot-uuids`의 ESP)이면 `boot: true`. PVE에서 게스트 볼륨인 디스크(zvol·RBD·NBD)는 `owner`(`"VMID 100"`, `"zvol rpool/swap"`) (v0.78.14+) |
| GET | `/api/v1/disks/iostat` | O | I/O 통계 |
| POST | `/api/v1/disks/usage` | O | 디스크 사용량 |
| GET | `/api/v1/disks/smartmontools-status` | O | smartmontools 설치 상태 |
| POST | `/api/v1/disks/install-smartmontools` | O | smartmontools 설치 |
| GET | `/api/v1/disks/:device/smart` | O | SMART 정보 (self-test 로그 포함, v0.27.0+; 진행 중인 self-test `self_test_running`/`self_test_remaining`, v0.78.9+) |
| POST | `/api/v1/disks/:device/smart/test` | O | SMART self-test 트리거 (`{type:short\|long}`, v0.27.0+). 응답 `minutes` = 예상 소요 분(v0.78.9+); 이미 진행 중이면 409 `SMART_TEST_IN_PROGRESS` |
| GET | `/api/v1/disks/:device/partitions` | O | 파티션 목록 |
| POST | `/api/v1/disks/:device/partitions` | O | 파티션 생성. 본문 `{start, end, fs_type, format}`. `fs_type`만으로는 parted가 기록하는 파티션 유형일 뿐이고 파티션은 비어 있다. `format: true`면 새 파티션을 그 파일시스템으로 포맷한다(`swap`은 `mkswap`, v0.78.14+). 포맷 도구가 없으면 디스크를 건드리기 전에 503 `TOOL_NOT_INSTALLED`, 파티션은 만들었지만 포맷하지 못하면 500 `PARTITION_NOT_FORMATTED`. 파티션 테이블이 없는 디스크면 409 `DISK_NO_PARTITION_TABLE` (v0.78.12+). 게스트 볼륨인 디스크면 409 `DISK_GUEST_VOLUME` (v0.78.14+) |
| POST | `/api/v1/disks/:device/partition-table` | O | 빈 디스크에 GPT 파티션 테이블 생성 (v0.78.12+). 이미 파티션 테이블이나 디스크 전체 파일시스템·LVM·RAID·ZFS 서명이 있으면 409 `DISK_NOT_EMPTY`, 사용 중이면 409 `DEVICE_IN_USE`, 디스크가 아니라 파티션이면 400. 게스트 볼륨이면 409 `DISK_GUEST_VOLUME` (v0.78.14+) |
| DELETE | `/api/v1/disks/:device/partitions/:number` | O | 파티션 삭제. `:number`는 파티션 번호(`nvme0n1p3`이면 `3`). LVM·RAID·ZFS·스왑이 쓰고 있으면 409 `DEVICE_IN_USE` (v0.78.10+). 부팅 파티션이면 409 `DISK_BOOT_PARTITION`, 논리 파티션을 담은 DOS 확장 파티션이면 409 `DEVICE_IN_USE`(details `device`, `logical`), 게스트 볼륨이면 409 `DISK_GUEST_VOLUME` (v0.78.14+) |

게스트 볼륨 가드(v0.78.14+): 장치를 바꾸는 핸들러(포맷·마운트·장치 스왑·파티션 생성/삭제/테이블·PV 생성·RAID 생성/추가·LV 제거/리사이즈)는 먼저 확인한다. PVE에서는 이름으로 — zd\*·rbd\*·nbd\*와 그 파티션, PVE가 게스트 볼륨에 붙이는 이름(`vm-N-disk-M`, `base-N-disk-M`, `vm-N-state-*`, `vm-N-cloudinit`, `snap_*`)의 LV, `/etc/pve/storage.cfg`의 `lvm` VG나 `lvmthin` thin pool에 있는 LV. 모든 호스트에서는 `/proc/*/fd`로 — 장치·그 장치가 속한 디스크·그 위에 쌓인 장치(dm, md)를 연 프로세스가 게스트(QEMU, `/qemu.slice/<vmid>.scope`, LXC)의 것이면 `DISK_GUEST_VOLUME`, 그 밖에 쓰기로 연 프로세스가 있으면 409 `DEVICE_IN_USE`(details `device`, `holder`). `DISK_GUEST_VOLUME`의 details는 `device`, `owner`(`"VMID 100"`, `"VM 100"`, `"CT 105"`, `"storage local-lvm"`), `DISK_BOOT_PARTITION`은 `device`.

### 파일시스템 (7개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/filesystems` | O | 파일시스템 목록. 패널이 마운트를 해제하지 않는 것에는 `protected: true`. ZFS는 데이터셋 대신 풀마다 한 줄이고 숫자도 풀의 것이다(`zfs list -d 0`) (v0.112.0+) |
| POST | `/api/v1/filesystems/format` | O | 파티션 포맷. 마운트·LVM·RAID·ZFS·스왑으로 사용 중이면 409 `DEVICE_IN_USE` (v0.78.10+). 게스트 볼륨이면 409 `DISK_GUEST_VOLUME`, 부팅 파티션(이 든 디스크)이면 409 `DISK_BOOT_PARTITION` (v0.78.14+) |
| POST | `/api/v1/filesystems/mount` | O | 마운트. 게스트 볼륨이면 409 `DISK_GUEST_VOLUME` (v0.78.14+) |
| POST | `/api/v1/filesystems/unmount` | O | 언마운트 |
| POST | `/api/v1/filesystems/resize` | O | 파일시스템 리사이즈 |
| GET | `/api/v1/filesystems/expand-check` | O | 파일시스템 확장 가능 여부. 로컬 파일시스템만 보고(`df -l`), 디스크의 여유 공간은 `growpart --dry-run`이 `CHANGE`라고 할 때만 후보가 된다 (v0.78.14+) |
| POST | `/api/v1/filesystems/expand` | O | 파일시스템 확장 |

### LVM (10개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/lvm/pvs` | O | PV 목록. `?warnings=1`이면 `{items, warnings}`(`warnings`는 LVM이 보고서 옆에 찍은 경고 줄), 없으면 목록 그대로 (v0.78.14+) |
| GET | `/api/v1/lvm/vgs` | O | VG 목록. `?warnings=1`은 PV 목록과 같다 (v0.78.14+) |
| GET | `/api/v1/lvm/lvs` | O | LV 목록. `?warnings=1`은 PV 목록과 같다. LV마다 `metadata_percent`(thin pool의 메타데이터 사용률), PVE에서 게스트·스토리지가 가진 볼륨은 `owner`(`"VMID 100"`, `"storage local-lvm"`) (v0.78.14+) |
| POST | `/api/v1/lvm/pvs` | O | PV 생성. 게스트 볼륨이면 409 `DISK_GUEST_VOLUME`, 부팅 파티션(이 든 디스크)이면 409 `DISK_BOOT_PARTITION` (v0.78.14+) |
| POST | `/api/v1/lvm/vgs` | O | VG 생성 |
| POST | `/api/v1/lvm/lvs` | O | LV 생성. `%`가 든 크기(`100%FREE`)는 `-l`로 넘긴다 (v0.78.14+) |
| DELETE | `/api/v1/lvm/pvs/:name` | O | PV 제거 |
| DELETE | `/api/v1/lvm/vgs/:name` | O | VG 제거 |
| DELETE | `/api/v1/lvm/lvs/:vg/:name` | O | LV 제거. `-f` 없이 비활성화한 뒤 제거한다. 볼륨이 남은 thin pool이면 409 `LV_HAS_DEPENDENTS`(details `lv`), 열려 있으면 409 `DEVICE_IN_USE`, PVE에서 게스트 볼륨이나 스토리지의 VG·thin pool이면 409 `DISK_GUEST_VOLUME`, 없는 LV면 404 `NOT_FOUND` (v0.78.14+) |
| POST | `/api/v1/lvm/lvs/resize` | O | LV 리사이즈. 본문 `{vg, name, size, shrink}`. `size`는 `20G`·`+5G`·`100%FREE`·`+100%FREE`(`%`는 `-l`). 지금보다 작아지면 `shrink: true` 없이는 409 `LV_SHRINK_CONFIRM_REQUIRED`(details `lv`), 열린 볼륨을 줄이려 하면 409 `DEVICE_IN_USE`, PVE에서 게스트 볼륨이나 스토리지가 가진 볼륨이면 409 `DISK_GUEST_VOLUME`(스토리지의 thin pool 자체는 늘릴 수 있다) (v0.78.14+) |

### RAID (6개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/raid` | O | RAID 어레이 목록. `/proc/mdstat`의 배열마다 하나 — 비활성 배열(`inactive`, 개인성이 없어 `level`이 빌 수 있다)과 읽기 전용 배열도 든다. `state`는 `mdadm --detail`의 상태(`clean, degraded`처럼 쉼표로 이은 낱말)이고, 커널이 읽기 전용이라고 하면 그 낱말을 덧붙인다(`clean, auto-read-only`, `clean, read-only`). mdadm이 없으면 503 `TOOL_NOT_INSTALLED` |
| GET | `/api/v1/raid/:name` | O | RAID 어레이 상세 |
| POST | `/api/v1/raid` | O | RAID 어레이 생성. 멤버가 게스트 볼륨이면 409 `DISK_GUEST_VOLUME`, 부팅 파티션(이 든 디스크)이면 409 `DISK_BOOT_PARTITION` (v0.78.14+) |
| DELETE | `/api/v1/raid/:name` | O | RAID 어레이 삭제 |
| POST | `/api/v1/raid/:name/add` | O | RAID 디스크 추가. 생성과 같은 가드 (v0.78.14+) |
| POST | `/api/v1/raid/:name/remove` | O | RAID 디스크 제거 |

### Swap (6개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/swap` | O | 스왑 정보 조회 |
| POST | `/api/v1/swap` | O | 스왑 생성. 본문 `{type, path, size_mb}`(파일) 또는 `{type, device, force}`(장치). 장치는 `sdb2`·`/dev/sdb2` 모두 받고 포맷과 같은 가드(사용 중 409 `DEVICE_IN_USE`, 게스트 볼륨 409 `DISK_GUEST_VOLUME`, 부팅 파티션 409 `DISK_BOOT_PARTITION`)를 거친다. 파일시스템·파티션 테이블 같은 서명이 있으면 `force: true` 없이는 409 `DISK_NOT_EMPTY`(details `device`, `signature`). 스왑 파일은 ZFS면 400 `SWAP_UNSUPPORTED_FS`(details `fs`), btrfs면 NOCOW(`chattr +C`)로 만들고, 만든 뒤 어느 단계에서 실패해도 파일을 지운다 (v0.78.14+). 재부팅 뒤에도 켜지도록 `/etc/fstab`에 적고, 적지 못하면 `persisted: false`와 이유를 답한다 (v0.112.0+) |
| DELETE | `/api/v1/swap` | O | 스왑 끄기. 패널이 적은 `/etc/fstab` 항목도 지운다. 직접 적은 항목은 남기고 `kept: true` (v0.112.0+) |
| PUT | `/api/v1/swap/swappiness` | O | swappiness 설정 |
| GET | `/api/v1/swap/resize-check` | O | 스왑 리사이즈 가능 여부 |
| PUT | `/api/v1/swap/resize` | O | 스왑 리사이즈 |

### 방화벽 - UFW (10개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/firewall/status` | O | UFW 상태 조회 |
| POST | `/api/v1/firewall/enable` | O | UFW 활성화 |
| POST | `/api/v1/firewall/disable` | O | UFW 비활성화 |
| GET | `/api/v1/firewall/rules` | O | UFW 규칙 목록. 꺼져 있으면 `pending`에 켤 때 적용될 규칙(`ufw show added`의 줄, 앞의 `ufw ` 제외) (v0.112.0+) |
| POST | `/api/v1/firewall/rules` | O | UFW 규칙 추가 |
| DELETE | `/api/v1/firewall/rules/:number` | O | UFW 규칙 삭제 |
| GET | `/api/v1/firewall/ports` | O | 리스닝 포트 목록 |
| GET | `/api/v1/firewall/docker` | O | Docker 방화벽 규칙 목록 |
| POST | `/api/v1/firewall/docker/rules` | O | Docker 방화벽 규칙 추가 |
| DELETE | `/api/v1/firewall/docker/rules/:number` | O | Docker 방화벽 규칙 삭제 |

### 방화벽 - Fail2ban (11개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/fail2ban/status` | O | Fail2ban 상태 확인 |
| POST | `/api/v1/fail2ban/install` | O | Fail2ban 설치 |
| GET | `/api/v1/fail2ban/templates` | O | Jail 템플릿 목록 |
| GET | `/api/v1/fail2ban/jails` | O | Jail 목록 |
| POST | `/api/v1/fail2ban/jails` | O | Jail 생성 (journal만 있는 호스트에서는 auth.log·mail.log를 읽는 템플릿이 그 파일 대신 `backend = systemd`로 journal을 읽는다) |
| DELETE | `/api/v1/fail2ban/jails/:name` | O | Jail 삭제 |
| GET | `/api/v1/fail2ban/jails/:name` | O | Jail 상세 |
| POST | `/api/v1/fail2ban/jails/:name/enable` | O | Jail 활성화 |
| POST | `/api/v1/fail2ban/jails/:name/disable` | O | Jail 비활성화 |
| PUT | `/api/v1/fail2ban/jails/:name/config` | O | Jail 설정 변경 |
| POST | `/api/v1/fail2ban/jails/:name/unban` | O | IP 차단 해제 |

### 패키지 관리 (16개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/packages/updates` | O | 업데이트 확인 |
| GET | `/api/v1/packages/pending` | O | 서버가 이미 받아 둔 목록으로 본 업데이트. 아무것도 내려받지 않는다. `updates`(보안 저장소의 것은 `security: true`)·`total`·`security`·`lists_at`(목록을 받은 시각)·`reboot_required_since`(다시 시작이 필요하면 그때부터) (v0.113.0+) |
| POST | `/api/v1/packages/upgrade` | O | 패키지 업그레이드 (트랜잭션, SSE) |
| POST | `/api/v1/packages/install` | O | 패키지 설치 |
| POST | `/api/v1/packages/install-stream` | O | 패키지 설치 (트랜잭션, SSE) |
| GET | `/api/v1/packages/transaction` | O | 실행 중이거나 마지막 패키지 트랜잭션 |
| GET | `/api/v1/packages/transaction/stream` | O | 패키지 트랜잭션 스트림 다시 받기 (SSE) |
| POST | `/api/v1/packages/remove` | O | 패키지 제거 |
| GET | `/api/v1/packages/search` | O | 패키지 검색 |
| GET | `/api/v1/packages/docker-status` | O | Docker 상태 확인 |
| POST | `/api/v1/packages/install-docker` | O | Docker 설치 (SSE) |
| GET | `/api/v1/packages/node-status` | O | Node.js 설치 상태 |
| POST | `/api/v1/packages/install-node` | O | Node.js 설치 (SSE) |
| GET | `/api/v1/packages/node-versions` | O | Node.js 설치된 버전 목록 |
| POST | `/api/v1/packages/node-switch` | O | Node.js 버전 전환 |
| POST | `/api/v1/packages/node-install-version` | O | Node.js 특정 버전 설치 (SSE) |
| POST | `/api/v1/packages/node-uninstall-version` | O | Node.js 특정 버전 삭제 |

### AI 워크스페이스 (10개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/ai/tools` | O | 계정별 CLI 설치 상태 |
| POST | `/api/v1/ai/tools/:tool/install-stream` | O | AI CLI 설치 (SSE) |
| POST | `/api/v1/ai/tools/:tool/update-stream` | O | AI CLI 업데이트 (SSE) |
| GET | `/api/v1/ai/dirs` | O | 작업 디렉터리 제안 |
| GET | `/api/v1/ai/sessions` | O | 세션 목록 |
| POST | `/api/v1/ai/sessions` | O | 세션 생성 |
| PATCH | `/api/v1/ai/sessions/:id` | O | 세션 이름 변경 |
| POST | `/api/v1/ai/sessions/:id/rerun` | O | 도구 다시 실행 |
| POST | `/api/v1/ai/sessions/:id/restart` | O | 종료된 세션 다시 시작 |
| DELETE | `/api/v1/ai/sessions/:id` | O | 세션 종료 |
| GET | `/api/v1/ai/sessions/:id/text` | O | 세션 기록을 평문으로 |
| GET | `/api/v1/ai/sessions/:id/scrollback` | O | 기록 보기용 사본(색 포함, pane 상태·크기) |
| POST | `/api/v1/ai/sessions/:id/upload` | O | 세션에 파일 첨부 (multipart, 25 MiB), 저장된 절대 경로 응답 |
| GET | `/api/v1/ai/prefs` | O | 터미널 페이지의 스니펫·키 줄 구성 (접속한 노드) |
| PUT | `/api/v1/ai/prefs/snippets` | O | 스니펫 목록 전체 저장 |
| PUT | `/api/v1/ai/prefs/keysets` | O | 키 줄 구성 저장 |

### Docker - 컨테이너 (11개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/docker/containers` | O | 컨테이너 목록 |
| POST | `/api/v1/docker/containers` | O | 독립 컨테이너 생성 (v0.23.0+) |
| GET | `/api/v1/docker/containers/stats/batch` | O | 컨테이너 배치 stats |
| GET | `/api/v1/docker/containers/:id/inspect` | O | 컨테이너 상세 |
| GET | `/api/v1/docker/containers/:id/stats` | O | 컨테이너 리소스 |
| POST | `/api/v1/docker/containers/:id/start` | O | 컨테이너 시작 |
| POST | `/api/v1/docker/containers/:id/stop` | O | 컨테이너 중지 |
| POST | `/api/v1/docker/containers/:id/restart` | O | 컨테이너 재시작 |
| POST | `/api/v1/docker/containers/:id/pause` | O | 컨테이너 일시정지 |
| POST | `/api/v1/docker/containers/:id/unpause` | O | 컨테이너 일시정지 해제 |
| DELETE | `/api/v1/docker/containers/:id` | O | 컨테이너 삭제 |

### Docker - 이미지 (5개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/docker/images` | O | 이미지 목록 |
| GET | `/api/v1/docker/images/search` | O | Docker Hub 이미지 검색 |
| POST | `/api/v1/docker/images/pull` | O | 이미지 풀 |
| GET | `/api/v1/docker/images/updates` | O | 이미지 업데이트 확인 |
| DELETE | `/api/v1/docker/images/:id` | O | 이미지 삭제 |

### Docker - 볼륨 (3개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/docker/volumes` | O | 볼륨 목록 |
| POST | `/api/v1/docker/volumes` | O | 볼륨 생성 |
| DELETE | `/api/v1/docker/volumes/:name` | O | 볼륨 삭제 |

### Docker - 네트워크 (4개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/docker/networks` | O | 네트워크 목록 |
| POST | `/api/v1/docker/networks` | O | 네트워크 생성 |
| DELETE | `/api/v1/docker/networks/:id` | O | 네트워크 삭제 |
| POST | `/api/v1/docker/networks/:id/:operation` | O | 기존 컨테이너를 네트워크에 연결(`connect`)·해제(`disconnect`) (v0.78.0+) |
| GET | `/api/v1/docker/networks/:id/inspect` | O | 네트워크 상세 조회 |

### Docker - Prune (5개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| POST | `/api/v1/docker/prune/containers` | O | 중지된 컨테이너 정리 |
| POST | `/api/v1/docker/prune/images` | O | 미사용 이미지 정리 |
| POST | `/api/v1/docker/prune/volumes` | O | 미사용 볼륨 정리 |
| POST | `/api/v1/docker/prune/networks` | O | 컨테이너가 하나도 없는(멈춘 것도 없는) 네트워크 정리. Docker의 prune과 달리 멈춘 스택의 네트워크는 둔다 |
| POST | `/api/v1/docker/prune/all` | O | 전체 정리 |

### Docker - Compose (36개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/docker/compose` | O | Compose 프로젝트 목록 |
| GET | `/api/v1/docker/compose/cluster-stacks` | O | 클러스터 전체 노드의 스택 집계 (오프라인 노드는 오류 표시와 빈 목록) |
| POST | `/api/v1/docker/compose/:project/diff` | O | 배포된 YAML과 편집 중인 YAML의 변경 요약 (배포 전 미리보기, v0.78.0+) |
| POST | `/api/v1/docker/compose` | O | Compose 프로젝트 생성 |
| POST | `/api/v1/docker/compose/import` | O | GitHub 저장소에서 compose 가져와 스택 생성 |
| GET | `/api/v1/docker/compose/:project` | O | Compose 프로젝트 상세 |
| PUT | `/api/v1/docker/compose/:project` | O | Compose YAML 수정 |
| DELETE | `/api/v1/docker/compose/:project` | O | Compose 프로젝트 삭제 |
| POST | `/api/v1/docker/compose/:project/up` | O | Compose 시작 |
| POST | `/api/v1/docker/compose/:project/up-stream` | O | Compose 시작 (SSE 스트리밍) |
| POST | `/api/v1/docker/compose/:project/stop` | O | 컨테이너·네트워크를 남긴 채 프로세스만 중지 (v0.78.0+) |
| POST | `/api/v1/docker/compose/:project/down` | O | Compose 내리기 (컨테이너·네트워크 제거) |
| GET | `/api/v1/docker/compose/:project/env` | O | 환경변수 파일 조회 |
| PUT | `/api/v1/docker/compose/:project/env` | O | 환경변수 파일 수정 |
| GET | `/api/v1/docker/compose/:project/services` | O | 서비스 목록 |
| POST | `/api/v1/docker/compose/:project/services/:service/restart` | O | 서비스 재시작 |
| POST | `/api/v1/docker/compose/:project/services/:service/stop` | O | 서비스 중지 |
| POST | `/api/v1/docker/compose/:project/services/:service/start` | O | 서비스 시작 |
| GET | `/api/v1/docker/compose/:project/services/:service/logs` | O | 서비스 로그 |
| POST | `/api/v1/docker/compose/:project/validate` | O | Compose 설정 검증 |
| POST | `/api/v1/docker/compose/:project/check-updates` | O | 스택 이미지 업데이트 확인 |
| POST | `/api/v1/docker/compose/:project/update` | O | 스택 업데이트 (풀 + 재생성) |
| POST | `/api/v1/docker/compose/:project/update-stream` | O | 스택 업데이트 (SSE 스트리밍) |
| POST | `/api/v1/docker/compose/:project/rollback` | O | 스택 롤백 |
| GET | `/api/v1/docker/compose/:project/has-rollback` | O | 롤백 가능 여부 확인 |
| PUT | `/api/v1/docker/compose/:project/healthcheck/:service` | O | 서비스 헬스체크 추가/수정 |
| DELETE | `/api/v1/docker/compose/:project/healthcheck/:service` | O | 서비스 헬스체크 제거 |
| POST | `/api/v1/docker/compose/:project/healthcheck/:service/test` | O | 서비스 헬스체크 테스트 실행 |
| POST | `/api/v1/docker/compose/:project/migrate/preflight` | O | 노드 간 스택 이관 사전 점검 (매니저 전용, 에이전트의 스택은 요청을 받은 매니저가 점검) |
| POST | `/api/v1/docker/compose/:project/migrate` | O | 노드 간 스택 이관 (SSE, 매니저 전용, 에이전트의 스택은 요청을 받은 매니저가 중개) |
| GET | `/api/v1/docker/compose/migrate/target-info` | 내부 | 대상 노드의 사전 점검 사실 (`import_policy` 포함) |
| POST | `/api/v1/docker/compose/migrate-import` | 내부 | 이관 번들 수신 (정책 헤더는 보내는 매니저가) |
| GET | `/api/v1/docker/compose/:project/migrate-source/info` | 내부 | 원본 세션 — 원본 쪽 사전 점검 사실 |
| POST | `/api/v1/docker/compose/:project/migrate-source` | 내부 | 원본 세션 (SSE) — 정지·포장, `ready`, 결과 대기 |
| GET | `/api/v1/docker/compose/:project/migrate-source/bundle` | 내부 | 원본 세션의 번들 (`?session=`) |
| POST | `/api/v1/docker/compose/:project/migrate-source/outcome` | 내부 | 원본 세션에 결과 알림 (`?session=`) |

### 앱스토어 (6개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/appstore/categories` | O | 앱스토어 카테고리 목록 |
| GET | `/api/v1/appstore/apps` | O | 앱 목록 (카테고리 필터) |
| GET | `/api/v1/appstore/apps/:id` | O | 앱 상세 정보 + Compose YAML |
| POST | `/api/v1/appstore/apps/:id/install` | O | 앱 설치 |
| DELETE | `/api/v1/appstore/apps/:id` | O | 앱 제거 (노드별, `?keep_data=true`면 데이터 보존) |
| GET | `/api/v1/appstore/installed` | O | 설치된 앱 목록 |
| POST | `/api/v1/appstore/refresh` | O | 앱스토어 캐시 갱신 |

### 클러스터 (28개)

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/cluster/status` | O | 클러스터 상태 (활성화 여부, 노드 수, 리더) |
| GET | `/api/v1/cluster/overview` | O | 클러스터 개요 (노드 목록 + 집계 메트릭) |
| GET | `/api/v1/cluster/nodes` | O | 노드 목록 (상태, 역할, 라벨, `kind`: `manager`·`agent` — 종류가 생기기 전에 기록된 노드에는 이 필드가 없고 매니저다. 에이전트는 `role`이 비어 있다. `addresses`: 그 노드에 닿는 IP 전부, 등록 주소 먼저) |
| POST | `/api/v1/cluster/token` | O | 참가 토큰 생성 (TTL, `kind`: `manager`(기본)·`agent` 지정 가능). 응답: `token`, `kind`, `expires_at`, `grpc_port`, `advertise_address`, `ca_pin`(가입 명령의 `--ca`) |
| GET | `/api/v1/cluster/tokens` | O | 대기 중 참가 토큰 목록 (마스킹, `kind`, v0.19.0+) |
| DELETE | `/api/v1/cluster/tokens/:id` | O | 참가 토큰 폐기 (v0.19.0+, 없는 토큰은 404) |
| DELETE | `/api/v1/cluster/nodes/:id` | O | 노드 제거 (팔로워 요청은 리더로 전달, 리더 자신은 불가. Raft 구성의 투표자 둘 중 하나를 빼면 409 `CLUSTER_QUORUM` — `?force=true`로 확인. 구성이 투표자로 두지 않은 노드(비투표자·에이전트·peers.json 복구가 남긴 기록)는 거부하지 않음) |
| POST | `/api/v1/cluster/nodes/:id/dismiss-offline` | O | 서버 끊김 넘기기 |
| DELETE | `/api/v1/cluster/nodes/:id/dismiss-offline` | O | 넘긴 끊김 되돌리기 |
| PATCH | `/api/v1/cluster/nodes/:id/labels` | O | 노드 라벨 수정 |
| PUT | `/api/v1/cluster/name` | O | 클러스터 이름 변경 (v0.78.6+) |
| PATCH | `/api/v1/cluster/nodes/:id/address` | O | 노드 주소 수정 |
| POST | `/api/v1/cluster/panel-ca` | O | 노드의 패널 CA를 복제 상태에 등록 (리더 전용, 팔로워가 대신 요청) |
| GET | `/api/v1/cluster/events` | O | 최근 기록: 참가·제거·주소와 라벨 변경·끊김과 복귀·새 리더. 리더의 메모리에만 있고(최근 200개), 팔로워는 리더에게 물어 답한다 — 리더가 없으면 자기 것. 패널이 다시 시작돼 처음 듣는 서버는 기록이 아니다: 클러스터가 알던 상태에서 바뀐 것만 적는다 |
| POST | `/api/v1/cluster/leader-transfer` | O | 리더십 이전 |
| POST | `/api/v1/cluster/nodes/:id/convert` | O | 매니저를 같은 ID의 에이전트로 전환 (202, 리더가 실행) |
| POST | `/api/v1/cluster/become-agent` | 내부 | 전환의 노드 쪽 절반 (리더가 부름) |
| POST | `/api/v1/cluster/nodes/:id/promote` | O | 에이전트를 같은 ID의 매니저로 승격 (202, 리더가 실행) |
| POST | `/api/v1/cluster/init` | O | 클러스터 초기화 (CA 생성, Raft 부트스트랩) |
| POST | `/api/v1/cluster/join` | O | 기존 클러스터 참가 (pre-flight 검증 포함) |
| POST | `/api/v1/cluster/leave` | O | 클러스터 탈퇴 (서비스 재시작, quorum 가드 `?force=`) |
| POST | `/api/v1/cluster/disband` | O | 클러스터 해산 (팔로워 요청은 리더로 전달, 알리지 못한 에이전트는 응답에) |
| GET | `/api/v1/cluster/interfaces` | O | 네트워크 인터페이스 목록 (클러스터 초기화용) |
| POST | `/api/v1/cluster/update` | O | 클러스터 전체 업데이트 오케스트레이션 (SSE, 리더 전용) |
| POST | `/api/v1/cluster/rotate/jwt` | O | 클러스터 JWT 키 교체 — 모든 매니저의 모든 세션이 끝남 (리더가 실행) |
| POST | `/api/v1/cluster/rotate/proxy` | O | 매니저 내부 프록시 비밀 재교체 (202, 리더가 실행) |
| POST | `/api/v1/cluster/rotate/agent-keys` | O | 모든 에이전트 키 교체 (202, 리더가 실행, 오프라인 에이전트는 돌아와서) |
| POST | `/api/v1/cluster/rotate/ca` | O | 클러스터 CA 교체 시작 (202, 리더가 실행, `phase_timeout`) |
| POST | `/api/v1/cluster/rotate/ca/abort` | O | CA 교체 중단 — `promote` 전까지만 (202) |
| GET | `/api/v1/cluster/rotation` | O | 비밀 교체의 노드별 상태 (리더가 답함, 비밀은 싣지 않음) |

### 그룹 작업 (17개)

매니저 전용. 쓰기와 미리 보기는 리더가 처리하고(팔로워는 전달), 나머지는 받은 매니저가 자기 복제 상태에서 답한다. 상세는 위의 "그룹 작업 API".

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/cluster/tasks` | O | 작업 목록 (내장 작업 먼저, 읽기 전용 표시) |
| POST | `/api/v1/cluster/tasks` | O | 작업 저장 (리더, `{yaml}`) |
| POST | `/api/v1/cluster/tasks/validate` | O | 작업 문서 검사 — 줄 번호가 붙은 문제 목록 |
| POST | `/api/v1/cluster/tasks/format` | O | 작업 모델 → YAML 문서 (편집기의 카드 ↔ YAML 전환, 아무것도 쓰지 않음) |
| POST | `/api/v1/cluster/tasks/import/preview` | O | GitHub 폴더의 작업 파일과 가져온 작업의 비교 (리더, 아무것도 쓰지 않음) |
| POST | `/api/v1/cluster/tasks/import` | O | 미리 보기의 커밋에서 고른 파일 가져오기·다시 받기 (리더) |
| GET | `/api/v1/cluster/tasks/:id` | O | 작업 하나 (문서와 파싱 결과) |
| PUT | `/api/v1/cluster/tasks/:id` | O | 작업 수정 (리더, 내장·Git 작업은 409) |
| DELETE | `/api/v1/cluster/tasks/:id` | O | 작업 삭제 (리더, 내장 작업은 409) |
| POST | `/api/v1/cluster/task-runs/plan` | O | 미리 보기 — 순서, 빠지는 대상과 이유, 노드별 판정 (리더, 아무것도 기록하지 않음) |
| POST | `/api/v1/cluster/task-runs` | O | 실행 시작 (202, 리더) |
| GET | `/api/v1/cluster/task-runs` | O | 실행 목록 (최신순) |
| GET | `/api/v1/cluster/task-runs/:id` | O | 실행 하나 (머리 + 노드별 기록 + 단계 이름) |
| GET | `/api/v1/cluster/task-runs/:id/stream` | O | 실행 진행 (SSE, 어느 매니저든 답함) |
| POST | `/api/v1/cluster/task-runs/:id/stop` | O | 중지 (리더, `{force}`) |
| POST | `/api/v1/cluster/task-runs/:id/rerun` | O | 다시 실행 (202, 리더, `?only=failed` 또는 `{nodes}`) |
| GET | `/api/v1/cluster/task-runs/:id/nodes/:node/steps/:n/output` | O | 한 노드의 한 단계 출력 (`?skip=`, 노드에 물어 가져옴) |

### 작업 잡 (4개)

매니저와 에이전트 모두. 리더의 실행 엔진이 부르며 `?node=` 중계는 거부한다.

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| POST | `/api/v1/task-jobs` | 내부 | 단계 하나를 잡으로 시작 (새 ID는 201, 있는 ID는 200, 노드당 한 번에 하나) |
| POST | `/api/v1/task-jobs/check` | 내부 | 미리 보기의 단계별 판정 |
| GET | `/api/v1/task-jobs/:id` | 내부 | 잡 상태와 출력 조각 (`?skip=`) |
| POST | `/api/v1/task-jobs/:id/cancel` | 내부 | 잡 취소 (`force`일 때만) |

### 에이전트 설치 (11개)

매니저 전용. 모두 리더가 처리한다(팔로워는 전달). 진행·기록·출력·중지는 그룹 작업의 실행 라우트. 상세는 위의 "에이전트 설치 API".

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/cluster/agent-installs/tailnet` | O | 리더의 tailnet에서 설치할 수 있는 Linux 기기 (리더가 `tailscale status --json`을 읽음) |
| GET | `/api/v1/cluster/agent-installs/logins` | O | 저장된 로그인 목록 (비밀 없이, 있는지만) |
| POST | `/api/v1/cluster/agent-installs/logins` | O | 로그인 저장 (201) |
| PUT | `/api/v1/cluster/agent-installs/logins/:id` | O | 저장된 로그인 수정 (비워 둔 비밀은 유지) |
| DELETE | `/api/v1/cluster/agent-installs/logins/:id` | O | 저장된 로그인 삭제 |
| POST | `/api/v1/cluster/agent-installs` | O | SSH로 에이전트 설치 시작 (202, 리더, 서버 목록과 계정 — 비밀은 이 본문에만, 또는 저장된 로그인의 `id`) |
| POST | `/api/v1/cluster/agent-installs/:id/servers/:key/host-key` | O | 호스트 키 지문 승인·거절 (`{fingerprint, accept}`) |
| POST | `/api/v1/cluster/agent-installs/:id/servers/:key/standalone` | O | 단독 패널의 전환 확인·거절 (`{accept}`) |
| POST | `/api/v1/cluster/agent-installs/:id/proceed` | O | 검토로 멈춘 서버들의 설치 계속 |
| POST | `/api/v1/cluster/agent-installs/:id/servers/:key/recheck` | O | 연결 확인 다시 |
| POST | `/api/v1/cluster/agent-installs/:id/servers/:key/revert` | O | 되돌리기 (노드 제거 + 이번 실행이 설치한 것 정리) |

### 서버 에이전트 (3개)

상태는 매니저와 에이전트 모두(서버마다 `?node=`), 연결값은 매니저 전용(쓰기는 리더). 상세는 위의 "서버 에이전트 API".

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/agents/status` | O | 이 노드의 Zabbix·Wazuh 에이전트: 설치 상태, 설정 파일의 값, 실제 연결 (읽기만) |
| GET | `/api/v1/agents/settings` | O | 클러스터의 연결값 (저장 전이면 `saved: false`) |
| PUT | `/api/v1/agents/settings` | O | 연결값 저장 (리더, 정규화 뒤 검사, 64 KiB) |

### 알림 시스템 (17개)

`/alerts/connection`은 매니저 전용(쓰기는 리더). 상세는 위의 "알림 연결 API".

| 메서드 | 경로 | 인증 | 설명 |
|--------|------|------|------|
| GET | `/api/v1/alerts/channels` | O | 알림 채널 목록 (Discord/Telegram/Webhook) |
| POST | `/api/v1/alerts/channels` | O | 알림 채널 생성 |
| PUT | `/api/v1/alerts/channels/:id` | O | 채널 편집 |
| DELETE | `/api/v1/alerts/channels/:id` | O | 채널 삭제 |
| POST | `/api/v1/alerts/channels/:id/test` | O | 테스트 알림 발송 |
| GET | `/api/v1/alerts/rules` | O | 알림 규칙 목록 |
| POST | `/api/v1/alerts/rules` | O | 알림 규칙 생성 |
| PUT | `/api/v1/alerts/rules/:id` | O | 규칙 편집 |
| DELETE | `/api/v1/alerts/rules/:id` | O | 규칙 삭제 |
| GET | `/api/v1/alerts/history` | O | 알림 발송 이력 |
| DELETE | `/api/v1/alerts/history` | O | 이력 전체 삭제 |
| GET | `/api/v1/alerts/connection` | O | 패널의 알림이 가는 곳 (비밀은 끝 네 글자만) |
| PUT | `/api/v1/alerts/connection` | O | 연결: 시험 메시지가 받아들여지면 저장 (리더, 64 KiB) |
| PATCH | `/api/v1/alerts/connection` | O | 링크 주소·언어·끈 종류·끝남 기준 변경 (리더, 64 KiB) |
| DELETE | `/api/v1/alerts/connection` | O | 연결 끊기 (리더) |
| POST | `/api/v1/alerts/connection/test` | O | 시험 메시지 (리더) |
| POST | `/api/v1/alerts/connection/telegram` | O | 봇 확인과 대화방 찾기 (리더, 64 KiB) |

**스키마 요약:**
- **채널** (`alert_channels`): `{ id, type:"discord"|"telegram"|"webhook", name, config, enabled }`. `config`는 Discord `{"webhook_url":"…"}` / Telegram `{"bot_token":"…","chat_id":"…"}` / Webhook `{"webhook_url":"https://…"}`(v0.25.0+, Slack/Mattermost 호환 — `text` + 구조화 필드 POST). 생성·수정 본문의 `config`는 이 객체 그대로 보내며, 같은 JSON을 담은 문자열도 받습니다 — 저장은 어느 쪽이든 객체 텍스트이고, 객체가 아니면 `400 INVALID_VALUE`(#116 전에는 객체를 보내면 `400 INVALID_BODY`로 거부됐음). 수정은 부분 갱신이라 생략한 필드는 `enabled`까지 저장된 값을 유지합니다. 목록 응답의 `config`는 시크릿 키를 마스킹한 JSON 텍스트(문자열)입니다. `…/test`는 해당 채널로 테스트 알림 1건 발송.
- **규칙** (`alert_rules`): `{ id, name, type, condition(JSON), channel_ids(JSON 배열), severity:"info"|"warning"|"critical", cooldown(초), node_scope:"all"|"specific", node_ids(JSON), enabled, evaluated }`. `type`은 호스트형(`cpu`/`memory`/`disk`)이면 `condition={"operator":">","threshold":90}`, 컨테이너형(`container_down`/`container_oom`/`container_restart_loop`/`container_unhealthy`)이면 `condition={"container_pattern":"*","threshold_count":N,"window_seconds":N}`, LAN형(`lan_new_device`/`lan_address_conflict`/`lan_device_down`)이면 `condition`을 읽지 않는다(화면은 `"{}"`를 보낸다). `container_down`은 요청한 정지(마지막 start 뒤에, die 전 60초 안에 kill 이벤트가 있거나 마지막 start 뒤에 stop 이벤트가 기록된 경우 — docker stop·kill·restart, rm -f, compose stop·down, 패널 버튼)는 알리지 않으며 `condition`에 `"include_intentional_stops":true`가 있으면 그것도 알립니다(#135). `container_restart_loop`은 window 안의 비정상 종료(요청한 정지가 아닌 die) 횟수를 셉니다 — Docker는 재시작 정책으로 되살릴 때 `restart` 이벤트를 보내지 않습니다. 쿨다운은 규칙×대상 단위입니다 — 대상은 컨테이너형이면 컨테이너, LAN형이면 아래, 호스트형이면 없음(규칙 하나에 하나). LAN형은 이 노드가 스캔을 저장할 때마다(수동이든 주기든) 그 스캔이 알게 한 것으로 판정합니다(위 "LAN 스캔"의 "기기 대장"): `lan_new_device`는 새 기기마다 한 번(대상 MAC, 예: `New device on 10.20.30.0/24: 10.20.30.51 (02:42:ac:14:1e:33, Espressif, plug.lan)` — 제조사·이름은 알 때만), `lan_address_conflict`는 충돌한 주소마다 한 번(대상 `<망>/<주소>`, 확실: `Address conflict on 10.20.30.0/24: 10.20.30.12 is a server's address, and 02:42:ac:14:1e:4d (Example Electronics) answered on it.`, 의심: `Suspected address conflict on 10.20.30.0/24: 10.20.30.12 was held by 02:42:ac:14:1e:0c and 02:42:ac:14:1e:4d over the same period.`), `lan_device_down`은 지켜보는 기기가 연속 두 번째 스캔에서 안 보일 때(대상 MAC, `Front door (10.20.30.50, 02:42:ac:14:1e:32) was not found by the last 2 scans of 10.20.30.0/24. Last seen 2026-11-22 02:13 UTC.`)와 다시 보일 때(대상 `<MAC>/back` — 안 보임의 쿨다운에 막히지 않게, `Front door (10.20.30.50) is back on 10.20.30.0/24.`) 한 번씩. 기기 이름은 이름표, 없으면 호스트 이름, 없으면 MAC만. 충돌은 스캔 쪽에서 새 소식만 넘기므로(처음 보일 때, 또는 하루 넘게 없다가 돌아올 때 — 위 "기기 대장") 계속되는 충돌이 스캔마다 다시 가지 않으며, 쿨다운과 상관없고 패널을 재시작해도 같습니다. `lan_device_down`은 그 망에 주기 스캔이 켜져 있어야 의미가 있습니다. 평가되는 타입은 이 10개가 전부이고, 생성·수정은 다른 `type`을 `400 ALERT_RULE_TYPE_NOT_EVALUATED`(details `type`)로 거부합니다. v0.78.19까지는 화면이 `service`/`login`/`package`도 내놓고 서버가 그대로 저장했지만, 그 타입은 아무것도 평가하지 않아 알림이 한 번도 가지 않았습니다(#132). 그렇게 저장된 규칙은 목록에 `evaluated: false`로 나오고 삭제만 됩니다 — 수정은 `enabled`만 바꾸는 것까지 같은 코드로 거부합니다. `container_oom` 규칙은 보낸 `severity`와 상관없이 항상 `critical`로 발송되므로, 저장과 목록도 `critical`입니다(전에는 보낸 값을 저장·표시하고 발송만 `critical`이었음). `node_scope`는 `all` 또는 `specific`이고, `specific`이면 `node_ids`에 노드가 하나 이상 있어야 합니다. 아니면 생성과, 범위를 바꾸는 수정이 `400 INVALID_VALUE`로 거부됩니다 — 클러스터에서는 그런 규칙을 모든 노드가 건너뛰어, 화면에서 노드를 고르지 않고 저장한 규칙이 활성으로 표시된 채 발송되지 않았습니다.
- **이력** (`alert_history`): `GET`은 `?page=&limit=` 페이지네이션 → `{items[], total, page, limit}`. 각 항목 `{ rule_id, rule_name, type, severity, message, sent_channels(JSON), created_at }`. `DELETE`는 전체 삭제.

### SSE 스트리밍 (14개)

위 표들의 라우트 중 `Content-Type: text/event-stream`으로 응답하는 엔드포인트 목록. 자세한 이벤트 스키마는 `docs/specs/websocket-spec.md` 참조.

| 메서드 | 경로 | 용도 |
|--------|------|------|
| POST | `/api/v1/system/update` | SFPanel 자체 업데이트 |
| POST | `/api/v1/docker/images/pull` | Docker 이미지 풀 |
| POST | `/api/v1/docker/compose/:project/up-stream` | Compose 시작 스트리밍 |
| POST | `/api/v1/docker/compose/:project/update-stream` | Compose 업데이트 스트리밍 |
| POST | `/api/v1/packages/upgrade` | 패키지 업그레이드 (트랜잭션) |
| POST | `/api/v1/packages/install-stream` | 패키지 설치 (트랜잭션) |
| GET | `/api/v1/packages/transaction/stream` | 패키지 트랜잭션 스트림 다시 받기 |
| POST | `/api/v1/packages/install-docker` | Docker 엔진 설치 |
| POST | `/api/v1/packages/install-node` | Node.js/NVM 설치 |
| POST | `/api/v1/network/tailscale/install` | Tailscale 설치 |
| POST | `/api/v1/cluster/update` | 클러스터 멀티노드 업데이트 |
| POST | `/api/v1/docker/compose/:project/migrate` | 노드 간 스택 이관 |
| POST | `/api/v1/docker/compose/:project/migrate-source` | 이관의 원본 세션 (클러스터 내부) |
| GET | `/api/v1/cluster/task-runs/:id/stream` | 그룹 작업 실행의 진행 (어느 매니저든 자기 복제 상태에서 답함) |

### WebSocket (7개)

모두 `?token=<JWT>` 쿼리 파라미터 인증. `?node=<nodeID>` 파라미터로 클러스터 원격 릴레이 지원.

| 프로토콜 | 경로 | 인증 | 설명 |
|----------|------|------|------|
| WS | `/ws/metrics` | O (query) | 실시간 메트릭 (단일 sampler 공유, v0.24.0+) |
| WS | `/ws/cluster/overview` | O (query) | 클러스터 status+overview+이벤트 스냅샷 푸시 (v0.31.0+) |
| WS | `/ws/logs` | O (query) | 실시간 로그 스트리밍 |
| WS | `/ws/ai/attach` | O (ticket) | tmux 세션 연결 (`?session_id=`, 셸·AI CLI 세션, v0.73.0+) |
| WS | `/ws/terminal` | O (query) | 호스트 PTY 터미널 (영속, 256KB 스크롤백, 최대 20 세션; `?session_id=`로 재접속) |
| WS | `/ws/docker/containers/:id/logs` | O (query) | 컨테이너 로그 |
| WS | `/ws/docker/containers/:id/exec` | O (query) | 컨테이너 셸 exec |
| WS | `/ws/docker/compose/:project/logs` | O (query) | Compose 프로젝트 로그 (서비스 필터 가능) |

> **터미널 세션 목록 (REST)**: `GET /api/v1/terminal/sessions`로 현재 사용자의 영속 PTY 세션을 조회한 뒤 `/ws/terminal?session_id=<id>`로 재접속(reattach)합니다 (v0.19.0+).
