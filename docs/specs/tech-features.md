# SFPanel 기술 스택 & 기능 스펙

> 기능 목록 동기화: 2026-09-25 · 기준 버전: v0.78.0 · 변경 요약은 `CHANGELOG.md`
>
> 경량 서버 관리 웹 패널. 개인 서버 관리자 및 DevOps 팀을 위한 Docker 중심 관리 도구.
> 올인원 Go 바이너리 아키텍처 — React SPA를 `go:embed`로 포함하여 단일 실행 파일로 배포.
>
> 아래 **기능 목록**(§1–§28)은 v0.78.0까지의 기능을 다룹니다. 하단의 표 섹션(API/WS/SSE 엔드포인트, 프론트엔드 페이지)은 요약이며, 라우트 전수 목록은 `docs/specs/api-spec.md`, WS/SSE 스트리밍은 `docs/specs/websocket-spec.md`가 권위 문서입니다.

---

## 기술 스택

### 백엔드

| 기술 | 버전 | 용도 |
|------|------|------|
| Go | 1.25.12 | 서버 런타임, 올인원 바이너리 빌드 |
| Echo | v4.15.4 (`labstack/echo/v4`) | HTTP 웹 프레임워크 (라우팅, 미들웨어, CORS) |
| SQLite | v1.56.0 (`modernc.org/sqlite`) | 설정/세션/Compose 프로젝트 저장 (CGO-free 순수 Go 구현) |
| Docker Go SDK | v28.5.2 (`docker/docker`) | Docker 소켓 직접 통신 (컨테이너/이미지/볼륨/네트워크 관리) |
| docker/go-connections | v0.7.0 | Docker 클라이언트 커넥션 유틸 — 장수 클라이언트에 idle-connection 제한 (v0.55.0) |
| golang-jwt/jwt | v5.3.1 | JWT 토큰 생성 및 검증 (HS256) |
| pquerna/otp | v1.5.0 | TOTP 2단계 인증 시크릿 생성 및 코드 검증 |
| golang.org/x/crypto | v0.53.0 | bcrypt 패스워드 해싱 |
| gorilla/websocket | v1.5.3 | WebSocket 연결 (실시간 메트릭, 로그 스트리밍, 터미널, Docker exec) |
| gopsutil | v4.26.6 (`shirou/gopsutil/v4`) | 시스템 메트릭 수집 (CPU, 메모리, 디스크, 네트워크, 호스트 정보, 프로세스) |
| gopkg.in/yaml.v3 | v3.0.1 | YAML 설정 파일 파싱 |
| creack/pty | v1.1.24 | 서버 터미널 PTY (pseudo-terminal) 세션 생성 |
| hashicorp/raft | v1.7.3 | Raft 합의 알고리즘 (클러스터 리더 선출, 로그 복제) |
| raft-boltdb | v2.3.1 | Raft 로그/스냅샷 저장 (BoltDB 기반, 임베디드) |
| google.golang.org/grpc | v1.82.1 | 노드 간 gRPC 통신 (클러스터 제어 채널) |
| google.golang.org/protobuf | v1.36.11 | Protocol Buffers 직렬화 (gRPC 메시지 정의) |

### 프론트엔드

버전은 `web/package-lock.json` 해석(설치) 버전 기준 (package.json의 semver range와 다를 수 있음).

| 기술 | 버전 | 용도 |
|------|------|------|
| React | 19.2.7 | UI 라이브러리 (함수형 컴포넌트 + hooks) |
| TypeScript | 6.0.3 | 타입 안전성 |
| Vite | 8.1.0 (rolldown 기반) | 빌드 도구 및 개발 서버 (HMR) |
| Tailwind CSS | 4.3.0 | 유틸리티-퍼스트 CSS 프레임워크 |
| shadcn/ui | 4.10.0 (dev) | Radix UI 기반 재사용 컴포넌트 (Dialog, Table, Tabs, Button, Input 등) |
| Radix UI | 1.4.3 | 접근성 기반 헤드리스 UI 프리미티브 |
| React Router DOM | 7.18.2 | 클라이언트 사이드 라우팅 (SPA) |
| uplot | 1.6.32 | 시스템 메트릭 시계열 차트 (CPU/메모리 24시간 히스토리) |
| xterm.js | 6.0.0 (`@xterm/xterm`) | 웹 기반 터미널 에뮬레이터 |
| xterm Addons | fit 0.11.0, search 0.16.0 | 터미널 자동 크기 조절, 검색 (링크 감지는 자체 provider) |
| Monaco Editor | `@monaco-editor/react` 4.7.0 + monaco-editor 0.57.0 — `monaco-editor/editor` 슬림 임포트 (v0.49.0, 0.57에서 공식 진입점으로) | 파일 편집기 / Compose YAML 편집 (구문 강조, 자동 완성) |
| i18next | 26.3.1 | 다국어 지원 프레임워크 |
| react-i18next | 17.0.8 | React용 i18n 바인딩 |
| i18next-browser-languagedetector | 8.2.1 | 브라우저 언어 자동 감지 |
| Lucide React | 1.17.0 | 아이콘 라이브러리 |
| Sonner | 2.0.7 | 토스트 알림 |
| class-variance-authority | 0.7.1 | 컴포넌트 변형(variant) 관리 |
| clsx / tailwind-merge | 2.1.1 / 3.6.0 | 조건부 클래스명 결합 |
| marked / dompurify | 18.0.5 / 3.4.13 | 앱스토어 README 마크다운 렌더링 + sanitize |
| qrcode.react | 4.2.0 | 2FA 설정 QR + WireGuard 피어 클라이언트 config QR |
| vite-plugin-pwa | 1.3.0 | PWA 서비스워커 (수기 `public/manifest.json` 단일 매니페스트, v0.54.0) |
| @tanstack/react-virtual | 3.14.2 | 대용량 목록 가상 스크롤 (프로세스/로그) |

### 인프라 / 배포

| 기술 | 용도 |
|------|------|
| `go:embed` | React SPA (`web/dist`)를 Go 바이너리에 임베딩 — 단일 실행 파일 배포 |
| GoReleaser v2 | 크로스 컴파일 빌드 및 GitHub 릴리즈 자동화 (linux/amd64, linux/arm64) |
| GitHub Actions | CI/CD — 태그 푸시 시 자동 릴리즈 워크플로우 |
| systemd | 프로덕션 서비스 관리 (자동 시작, 재시작, 보안 하드닝) |
| Bash 설치 스크립트 | 원클릭 설치/업그레이드/삭제 (`scripts/install.sh`) |

### 프론트엔드 최적화

| 기법 | 구현 |
|------|------|
| **코드 스플리팅** | `React.lazy()` + `Suspense` — 모든 페이지 컴포넌트(41개)를 지연 로딩. 초기 번들 크기 감소 및 라우트별 온디맨드 로딩 |
| **공유 유틸리티** | `formatBytes()` 함수를 `web/src/lib/utils.ts`에 추출하여 Dashboard, Docker, Files, Network 등에서 재사용 |
| **SetupGuard 캐싱** | 초기 설정 상태 확인 API(`/auth/setup-status`)를 모듈 레벨 변수로 캐싱 — 매 라우트 전환마다 API 호출하지 않고 한 번만 확인 |
| **버전 정보 서버 제공** | `DashboardHandler.Version` 필드로 빌드 시 주입된 버전을 `/api/v1/system/info` 응답에 포함 (`version` 키) |

---

## 기능 목록

### 1. 시스템 대시보드

- **설명**: 노드 단위 서버 상태를 한눈에 파악하는 실시간 모니터링 대시보드. 클러스터 모드에서는 메뉴 위 서버 고르기에서 고른 서버 범위로 렌더되고, `?node=` 프록시를 통해 원격 노드 메트릭도 동일 UI로 표시된다.
- **데이터 로딩**: 초기 진입 시 단일 통합 엔드포인트 `GET /api/v1/system/overview`로 호스트 정보 + 현재 메트릭 + 히스토리 + 버전 + 업데이트 정보를 한 번에 수신(`DashboardOverview`). 서버는 host/metrics와 history를 goroutine 2개로 병렬 수집하고, 한 소스가 실패해도 500 대신 부분 데이터 + null 필드로 응답한다(대시보드가 장애의 첫 단서이므로 빈 화면보다 부분 표시 우선; UI가 null을 가드).
- **구성 (v0.78.0)**: 리소스 상태와 조치가 필요한 알림을 앞에 두고, 영향받는 컨테이너·관리 페이지로 바로 연결한다. 모바일에서는 섹션을 접을 수 있고, 갱신이 실패하면 마지막 성공 데이터를 유지한 채 다시 시도 버튼을 보인다. 차트는 시간·백분율 축, 데이터 공백 표시, 키보드·터치 구간 선택, 계열 토글, 접근성 데이터 표를 갖췄다.
- **주요 기능**:
  - 실시간 CPU/메모리/디스크/네트워크 메트릭 카드 (`/ws/metrics` WebSocket, 2초 간격; 우상단 연결 상태 Live/Disconnected 배지)
  - CPU/메모리 사용률 시계열 차트 (**1/4/12/24시간** 범위 토글 — `range` 쿼리로 서버에서 윈도우 조회)
  - 호스트 정보 (호스트명, OS, 플랫폼+버전, 커널, 업타임, CPU 코어 수, **주 IP 주소** — `getNetworkInterfaces()`로 기본 게이트웨이 인터페이스 IP)
  - 메모리 카드에 Swap 사용량 (스왑 비활성 시 "비활성" 처리)
  - 네트워크 I/O 실시간 송/수신 속도 + 누적 전송량
  - Docker 컨테이너 요약 (실행 중/중지/전체 카운트 + 최근 컨테이너 상태; "전체 보기" → `/docker`)
  - Top 프로세스 (CPU 사용률 기준, 10초 간격 자동 갱신)
  - 최근 시스템 로그 — **syslog / 방화벽 로그 탭 토글** (각 8 / 50줄; "전체 보기"는 로그 화면을 보고 있던 소스로 연다 — `/logs?source=syslog`·`/logs?source=firewall`)
  - **업데이트 배너**: `update_info.latest_version`가 현재 버전보다 높으면 상단 배너 표시 → `/settings?tab=system`로 이동
- **관련 엔드포인트**: `GET /system/overview`(통합), `GET /system/info`·`GET /system/metrics-history`(개별, 하위호환 유지), top 프로세스/컨테이너/로그 조회, `/ws/metrics`(클러스터 래핑 WS)
- **관련 기술**: gopsutil v4, gorilla/websocket, uPlot, Echo WebSocket, Raft 클러스터 프록시(`?node=`)

### 2. Docker 관리

- **설명**: Docker 리소스의 전체 생명주기를 웹 UI에서 관리. 5개 탭(스택/컨테이너/이미지/볼륨/네트워크) + 리소스 정리.
- **주요 기능**:
  - **컨테이너**: 목록 조회 (전체/실행 중/중지)와 목록 내 **CPU/메모리 스파크라인**(ContainerSparkline), 상세 검사 (포트/환경변수/마운트/네트워크), 시작/중지/재시작/삭제, 실시간 CPU/메모리 통계, **컨테이너 관측성 탭**(ContainerHistoryTab) — CPU/메모리 **히스토리 차트**(1h/6h/24h, `GET /containers/:id/metrics`)와 **수명주기 이벤트 타임라인**(die/oom/restart/health 등, `GET /containers/:id/events`), 실시간 로그 스트리밍 (WebSocket), 컨테이너 내부 셸 접속 (WebSocket + exec, TTY 리사이즈), **컨테이너 생성** (이미지/이름/포트/볼륨/환경변수/네트워크/명령어/재시작 정책), **헬스체크 컴포저**(HealthcheckComposerDialog로 healthcheck 설정을 생성·삽입)
  - **이미지**: 로컬 이미지 목록, 이미지 풀(SSE 진행률 스트리밍), 삭제(강제), **Docker Hub 검색**(설명/스타/공식 여부), **이미지 업데이트 확인**(`checkImageUpdates` — 실행 중 컨테이너가 쓰는 이미지의 레지스트리 최신 여부를 병렬 조회, 이미지별 타임아웃)
  - **볼륨**: 목록, 생성, 삭제(강제), 볼륨별 디스크 점유
  - **네트워크**: 목록, 생성(드라이버 선택: bridge 기본), 삭제, 상세 검사
  - **Docker Compose (Stacks)**: 설정 가능한 스택 루트(`server.stacks_path`, 기본 `/opt/stacks`) 디스크 스캔 기반 프로젝트 관리, Monaco 에디터 YAML 편집, `.env` 편집, `up -d`/`down`(이미지·볼륨 동시 삭제 옵션), 프로젝트 상태, **서비스별 제어**(시작/중지/재시작)와 로그, **스택 업데이트 확인·적용**(`POST /compose/:project/check-updates` → `…/update`/`…/update-stream` SSE)
    - **노드 간 스택 마이그레이션**(클러스터 전용): 대상 노드(`targetNodeId`)로의 콜드 마이그레이션 + 원본 처분(`disposition`: retain/delete/clone). 정의·`.env`·볼륨·바인드 데이터·이미지(save/load)를 콜드 패키징해 이전. **사전 점검**(arch/디스크/포트/덮어쓰기)과 **헬스 게이트**를 통과해야 적용하며, 덮어쓰기 시 정의/볼륨을 백업하고 실패 시 원복. 전송 진행률은 SSE로 스트리밍, **전송 속도 제한**(v0.51.0) 지원
      - 원본은 사전 점검에 차단이 없고, 대상이 답했으며(`target-unreachable`이면 거부), 대상에 서명하고 닿을 수 있을 때만 멈춘다
      - 대상은 덮어쓰기·승인한 위험 계층 항목(`acknowledgedRisks`)·원본의 종류를 번들이 아니라 보내는 매니저의 정책 헤더(`X-SFPanel-Migration-*`)로 받는다. 대상의 키로 서명된 요청이라 에이전트는 보낼 수 없다
      - **에이전트의 스택은 매니저가 중개**한다(원본 → 매니저 → 대상): `?node=<에이전트>`의 `/migrate`·`/migrate/preflight`는 요청을 받은 매니저가 실행하고, 에이전트의 원본 세션(`…/migrate-source`, 내부 전용)에서 번들을 디스크 없이 받아 대상에 흘려보낸 뒤 결과(`imported`/`failed`/`unknown`)를 알린다. 결과 없이 끊기면 원본은 번들이 통째로 나간 적이 없을 때만 다시 켠다. 중개하는 매니저는 Docker가 없어도 된다
      - 에이전트의 번들은 더 엄격하다: 위험 계층 compose는 운영자 승인이 있어야 하고, 바인드는 스택 디렉터리 안만 복원하며(밖이면 거부), 이미지는 대상에 없는 태그나 같은 이미지로만 적재한다. 원본 에이전트와 대상이 이 기능을 아는 릴리스여야 한다(`source-version`·`target-version` 차단). 운영 절차는 `cluster-ops.md`의 "Stack migrations"
  - **리소스 정리(Prune)**: 컨테이너/이미지/볼륨/네트워크 개별 + 전체 일괄
- **관련 기술**: Docker Go SDK, gorilla/websocket, xterm.js, Monaco Editor, uPlot(컨테이너 히스토리), SQLite `container_metrics_history`/`container_events`(마이그레이션 16·17)

### 3. 웹 터미널

- **설명**: 브라우저에서 서버 셸에 직접 접속하는 완전한 터미널 에뮬레이터
- **주요 기능**:
  - PTY (pseudo-terminal) 기반 실제 셸 세션 (/bin/bash 또는 /bin/sh)
  - 다중 탭 지원 (생성/닫기/이름 변경, localStorage 지속) — **(v0.76.0)** 터미널 페이지의 기본 세션은 tmux(§24)이고, 이 PTY 탭은 tmux가 없을 때의 **폴백**이자 '임시 셸' 경로다. 탭바는 없어지고 레일의 임시 세션 그룹에 나열된다
  - 세션 지속성 — 탭 전환/재연결 시 스크롤백 버퍼 재생 (서버 측 256KB 링 버퍼; 클라이언트 xterm 스크롤백 10,000줄과는 별개)
  - **보존 세션 재연결(reattach)**: 서버는 연결 끊김 후에도 PTY 세션과 스크롤백을 유지하므로, `GET /terminal/sessions`로 살아 있는 세션 목록을 조회해 피커에서 기존 세션 id에 다시 붙을 수 있음 (이전에는 프론트엔드가 항상 새 세션 id를 생성해 기존 세션에 도달 불가). **(v0.53.0)** reattach 시점의 liveness 판정 레이스 폐쇄. **(v0.76.0)** 피커는 레일의 임시 세션 그룹 안 '다시 연결' 목록으로 이동 (PTY 폴백 경로)
  - **(v0.53.0) 자동 재연결**: 끊긴 WS가 동일 PTY 세션에 bounded exponential backoff로 재접속, 서버 스크롤백 재생으로 세션 지속 (accept 후 즉시 드롭 시 tight-loop 방지 가드)
  - **(v0.53.0) 탭 per-node 네임스페이스**: 클러스터 노드 전환 시 다른 노드의 탭 상태를 재사용해 중복 PTY가 생기지 않도록 localStorage 키를 노드별로 분리
  - **(v0.53.0) 터미널/exec 세션 오픈 감사 기록**: `/ws/terminal`·컨테이너 exec 오픈이 `audit_logs`에 남음 (기존 `/ws/*` 감사 우회 폐쇄)
  - **(v0.53.0) CSWSH origin 검사 중앙화**: WS Origin 검증을 `internal/common/wsorigin`으로 일원화 (Tauri allowlist 포함)
  - 터미널 리사이즈 (PTY 동기화; **(v0.53.0)** 0×0 리사이즈 프레임 무시)
  - 폰트 크기 조절 (10~24px)
  - 터미널 내 텍스트 검색 (SearchAddon)
  - 웹 링크 자동 감지 및 클릭 (자체 provider — 프로그램이 줄을 끊어 찍은 긴 URL도 하나로, 길게 눌러 선택·복사도 같은 규칙), Unicode11 폭 처리 (CJK)
  - xterm 내부 팔레트는 Tokyo Night 고정 — **(v0.53.0)** 페이지 chrome(탭바/툴바/검색바/모바일 바)만 라이트/다크 테마 추종. **(v0.76.0)** 탭바 자리는 세션 레일·헤더가 대신하고, 레일·헤더·패널 프레임은 xterm 팔레트와 같은 값의 `--console*` 토큰으로 칠한다. 클리어 버튼 (Ctrl-L 전송)
  - 터치 기기의 입력 영역 (`TerminalInput`): 한글 조합·받아쓰기가 되는 작성창과, 세션 종류별 키 한 줄 (수식키 잠금, 화살표 반복)
  - 첨부: 사진·파일을 세션의 노드에 올리고 경로를 넣는다 — 작성창의 첨부 버튼·이미지 붙여넣기, 데스크톱은 터미널에 이미지 붙여넣기·파일 끌어놓기 (`POST /ai/sessions/:id/upload`, 25 MiB, `<홈>/.sfpanel-ai/uploads/<세션>/`, 세션 삭제 시 정리)
  - 스니펫(다시 보낼 글)과 키 줄 구성 편집 — 패널에 저장해 폰과 데스크톱이 같은 것을 쓴다 (`/ai/prefs`, `terminal_prefs` 표)
  - 유휴 세션 자동 정리 (설정 가능한 타임아웃, 기본 30분, 0=무제한) + **빈-리더 세션 5분 강제 회수** (탭 종료 후 PTY 누수 방지)
  - 최대 20 동시 세션, WS keepalive (30초 ping / 70초 read deadline), 사용자별 세션 키 바인딩, HOME 동적 해석(비-root 유닛 지원)
  - 키보드 단축키 (Ctrl+F 검색)
  - WS 인증: 단발성 ws-ticket(`POST /auth/ws-ticket`) 우선, 레거시 `?token=` fallback
- **관련 기술**: creack/pty, gorilla/websocket, xterm.js v6, xterm addons (Search/Unicode11), 자체 링크 provider

### 4. 파일 관리자

- **설명**: 서버 파일시스템을 웹 UI에서 탐색하고 편집하는 파일 매니저
- **주요 기능**:
  - 디렉토리 탐색 (브레드크럼 네비게이션, 직접 경로 입력)
  - 파일 읽기 (최대 5MB, Monaco 에디터; 초과 시 다운로드로 안내), 쓰기 최대 10MB, 다운로드 최대 2GB
  - 파일 생성/쓰기/저장 (`.bak` 백업은 스트리밍 복사)
  - 디렉토리 생성 (중첩 경로 자동 생성)
  - 파일/디렉토리 삭제 (지우면 시스템이 바로 멈추는 경로 14개는 정확히 그 경로일 때 삭제·옮기기를 거부: /, /bin, /sbin, /lib, /lib64, /boot, /proc, /sys, /dev, /run, /usr, /usr/bin, /usr/lib, /usr/sbin — 보안 장치가 아니라 잘못 누름 방지이며, 운영자가 일하는 /etc·/opt·/home·/var·/srv·/root는 넣지 않음)
  - **읽기 차단 경로(read-protected)**: /root/.ssh, 사용자 홈의 SSH 키/authorized_keys/known_hosts, 클러스터의 Raft 로그·스냅숏(`/var/lib/sfpanel/cluster/` — JWT 비밀·CA 키·에이전트 키·저장된 로그인이 평문) 등 → 403
  - **업로드 정책**: 웹 서빙 디렉토리(/var/www 등)에는 실행 확장자(.php/.sh/.cgi/.jsp 등) 및 .htaccess/.htpasswd/web.config 업로드 차단
  - 파일/디렉토리 이름 변경 (이동), 다운로드
  - **재귀 이름 검색** (`GET /files/search`): 현재 디렉토리 하위를 이름으로 재귀 탐색, 결과 수 상한 + 벽시계 데드라인으로 제한 (잘림 여부를 응답에 플래그)
  - **복사** (`POST /files/copy`): 파일/디렉토리 트리 복사 — 기존 파일 덮어쓰기·자기 자신으로의 복사·시스템 중요 경로 쓰기를 거부하고, 비정규 파일(심볼릭 링크 등)을 건너뛰어 심볼릭 링크를 통한 우회 차단
  - **다중 선택 삭제**: 행별 체크박스 + 일괄 삭제 (항목별 성공/실패 결과 요약)
  - 파일 업로드 (multipart, 상한은 설정값 `max_upload_size`)
  - 경로 유효성 검증 (절대 경로 필수, `filepath.Clean` 동등성으로 트래버설 차단, 심볼릭 링크 해석 재검증)
  - 우클릭 컨텍스트 메뉴 (행 + 빈 영역), 목록 정렬(디렉토리 우선), 타입별 아이콘, 권한/크기/수정시간 표시
- **관련 기술**: Go os 패키지, Monaco Editor, 30+ 프로그래밍 언어 구문 강조

### 5. 로그 뷰어

- **설명**: 시스템 및 애플리케이션 로그를 웹에서 조회하고 실시간 스트리밍하는 뷰어
- **주요 기능**:
  - 7개 사전 정의 로그 소스: System Log, Auth Log, Kernel Log, SFPanel, Package Manager (dpkg), Firewall (UFW/DOCKER-USER — kern.log grep 필터), Fail2ban
  - **커스텀 로그 소스 추가/삭제** (이름 + 파일 경로 지정, SQLite `custom_log_sources` 테이블에 저장)
  - **구조화된 파싱 뷰** (Firewall/Auth/Fail2ban/SFPanel — 원시/파싱 토글, 컬럼 테이블)
  - 줄 수 선택 (100, 500, 1000, 5000줄)
  - 실시간 스트리밍 모드 (WebSocket + `tail -F` — logrotate 자동 추적, Live 토글)
  - 로그 레벨 감지 및 색상 구분 (ERROR/FATAL=빨강, WARN=노랑, INFO=파랑, DEBUG=회색)
  - 로그 내 텍스트 검색 (하이라이트, 이전/다음 매치, Ctrl+F), 자동 스크롤 토글, 가상 스크롤
  - 로그 다운로드 (클라이언트 Blob), 줄 번호 표시
  - 커스텀 소스 경로 허용 목록: **`/var/log/` · `/opt/` 만** (세그먼트 경계 매칭 + 심볼릭 링크 해석 재검증; `/home`·`/tmp` 제외)
- **관련 기술**: tail 명령어, gorilla/websocket, WebSocket 기반 실시간 스트리밍

### 6. 프로세스 관리

- **설명**: 서버에서 실행 중인 모든 프로세스를 모니터링하고 제어
- **주요 기능**:
  - 전체 프로세스 목록 (PID, **PPID(부모 PID)**, 이름, 사용자, CPU%, 메모리%, **절대 RSS(상주 메모리)**, **nice 값**, 상태, 커맨드라인)
  - **프로세스 트리 뷰**: PPID 기반 부모→자식 트리 렌더 (사이클 가드 포함), 평면 목록과 토글
  - 프로세스 검색 (이름, 명령어, 사용자, PID로 필터링)
  - 정렬 (CPU, 메모리, PID, 이름)
  - 프로세스 종료 (SIGTERM, SIGKILL, SIGHUP, SIGINT 시그널 선택) + **작업 제어 시그널 STOP(일시정지)/CONT(재개)**
  - **renice**: 우선순위(nice) 변경 (−20..19로 클램프)
  - **sysguard 자기-보호**: 보호 PID(init/kthreadd/sfpanel) 및 패널이 직접 띄운 자식 프로세스(apt/docker compose/터미널 PTY 등, pgid 기준)에 대한 시그널 전송·renice 거부 (403, kill과 동일 가드)
  - 15초 간격 자동 갱신 (탭 비활성 시 일시정지), 대용량 목록 가상 스크롤
  - 실시간 시스템 리소스 요약 (CPU/메모리/Swap 사용률 바, `/ws/metrics`)
  - Top 프로세스 (대시보드용 별도 API `/system/processes`)
- **관련 기술**: gopsutil/v4 process, syscall 시그널, common/sysguard

### 7. Cron 작업 관리

- **설명**: 시스템 crontab을 웹 UI에서 관리
- **주요 기능**:
  - crontab 목록 조회 (작업, 환경변수, 주석 구분)
  - Cron 작업 생성 (스케줄 + 명령어)
  - Cron 작업 수정 (스케줄/명령어 변경)
  - Cron 작업 삭제
  - **지금 실행(run-now)** (`POST /cron/:id/run`): 스케줄과 무관하게 해당 작업의 명령어를 `sh -c`로 즉시 실행하고 출력을 캡처해 반환 (5분 타임아웃). 패널 권한(root)으로 cron이 사용할 동일 컨텍스트에서 실행되므로 새 권한 상승은 없고 테스트용 즉시 실행만 제공
  - 작업 활성화/비활성화 토글 (주석 처리 방식)
  - 스케줄 프리셋 (매분, 매시, 매일, 매주, 매월)
  - 스케줄 설명 자동 생성 ("Every 5 minutes", "@reboot" 등)
  - 스케줄 유효성 검증 (5-필드 형식 + @키워드, 클라이언트 사전 검증 + 개행 문자 거부)
  - 전체 타입 표시 모드 (env, comment 포함)
  - **낙관적 동시성 가드(`expected_raw`)**: 라인 인덱스 시프트로 다른 작업이 수정/삭제되는 것을 방지, 불일치 시 409 (`CRON_CONFLICT`)
  - crontab 미설치 노드: 목록은 빈 배열, 생성/수정/삭제는 503. `crontabMu`로 read-modify-write 직렬화
- **관련 기술**: crontab CLI (`crontab -l`, `crontab -`), 정규식 파싱

### 8. 패키지 관리

- **설명**: 시스템 패키지(apt) 업데이트 및 Docker 설치를 웹에서 관리
- **주요 기능**:
  - **Docker 상태 확인**: 설치 여부, 버전, 실행 상태, Docker Compose 사용 가능 여부
  - **Docker 원클릭 설치**: get.docker.com 스크립트 실행, SSE(Server-Sent Events)로 실시간 출력 스트리밍
  - **개발 도구 설치**: Node.js(NVM/LTS — 설치·버전 전환·삭제, LTS 원격 목록)
  - **시스템 업데이트 확인**: `apt list --upgradable` 파싱 (패키지명, 현재/신규 버전, 아키텍처)
  - **패키지 업그레이드**: 전체 또는 선택적 업그레이드 (`apt-get upgrade`, **SSE 스트리밍**)
  - **패키지 설치/제거**: 이름으로 설치/제거 (`apt-get install`/`remove`)
  - **패키지 검색**: `apt-cache search` 결과 표시 (최대 50건, 설치 상태 표시)
  - 패키지 이름 유효성 검증 (인젝션 방지), **dpkg 프런트엔드 락 사전 점검 → 점유 시 즉시 409**
  - 업스트림 설치 스크립트 SHA-256 핀(옵션, `SFPANEL_*_INSTALLER_SHA256` env; 기본 track-latest)
- **관련 기술**: apt/apt-get/apt-cache CLI, nvm/npm, SSE 스트리밍, 5분 명령 타임아웃

### 9. 네트워크 / VPN 관리

- **설명**: 서버 네트워크 인터페이스, DNS, 라우팅, 본딩 및 VPN 클라이언트(WireGuard, Tailscale)를 웹 UI에서 관리
- **주요 기능**:
  - **인터페이스**: 네트워크 인터페이스 목록 (이름/상태/IP/MAC/속도/MTU), 인터페이스 상세 정보, DHCP/Static 설정 변경, **물리/가상/루프백/Docker 인터페이스 분류** (Docker 그룹 접이식), 단일 집계 조회 `getNetworkStatus()`(interfaces+routes+dns)
  - **DNS**: DNS 서버 및 검색 도메인 조회
  - **라우팅**: 시스템 라우팅 테이블 조회
  - **본딩**: 네트워크 본드 목록, 생성 (모드/슬레이브/프라이머리 설정), 삭제
  - **Netplan**: 네트워크 설정 적용 (`netplan apply`)
  - **WireGuard VPN**: 설치 상태 확인 및 원클릭 설치, 인터페이스 목록/상세 (피어 정보 포함), 인터페이스 활성화/비활성화 (`wg-quick up/down`), 설정 파일 CRUD (생성/조회/수정/삭제), `.conf` 파일 업로드 지원, PrivateKey 마스킹
    - **피어 관리**: 원시 config 직접 편집 없이 UI에서 피어 추가/삭제. **키페어 생성**(`POST /network/wireguard/keypair`), **피어 추가**(`POST .../configs/:name/peers` — 검증된 `[Peer]` 블록을 config에 append, 인터페이스가 up이면 `wg set`으로 라이브 적용), **피어 삭제**(`DELETE .../configs/:name/peers?public_key=…` — base64 키에 `/`·`+`가 포함되므로 경로 세그먼트 대신 쿼리로 전달), **부팅 자동시작 토글**(`wg-quick@<name>` enable/disable). public key / preshared key / CIDR / endpoint 입력은 서버 측 검증, 중복 피어는 409 거부
    - **클라이언트 config + QR**: 피어 추가 시 클라이언트 키페어를 생성하고 클라이언트 config를 **브라우저 측에서 조립** — **서버는 클라이언트 PrivateKey를 절대 저장하지 않음**(표준 WireGuard 온보딩). 복사 가능한 텍스트 + 모바일 임포트용 **QR 코드**로 렌더. 서버 PublicKey/리슨 포트는 인터페이스가 down이어도 config의 PrivateKey/포트에서 파생하므로 터널 시작 전에도 유효한 클라이언트 config가 생성됨 (v0.39.0–v0.40.0)
  - **Tailscale VPN**: 설치 상태 확인 및 **SSE 스트리밍 설치 출력** (공식 install.sh), 연결/해제/로그아웃, Auth Key 입력 또는 브라우저 인증 URL 자동 오픈, 자기 노드 정보 (Hostname/IPv4·IPv6/OS/Tailnet/MagicDNS), 피어 목록 (호스트명/IP/OS/온라인/트래픽), Exit Node 선택/해제, **Accept Routes / Advertise Exit Node 토글**, 버전 확인 및 업데이트 체크
- **관련 기술**: Netplan CLI, ip/networkctl, wg/wg-quick, tailscale CLI

### 10. 디스크 관리

- **설명**: 서버 디스크, 파티션, 파일시스템, LVM, RAID, Swap을 웹 UI에서 관리
- **주요 기능**:
  - **디스크 개요**: 디스크 목록 (이름/크기/모델/시리얼), I/O 통계, 디스크 사용량 분석 (경로/깊이별)
  - **SMART 모니터링**: smartmontools 설치 상태 확인 및 원클릭 설치, 디스크별 SMART 정보 조회. **SMART 자기 검사 트리거**(`POST /disks/:device/smart/test`, type=`short`/`long` — smartctl이 ETA를 즉시 반환하고 검사는 드라이브에서 백그라운드 수행) + **자기 검사 로그 파싱·표시**(검사 종류/상태/통과·실패/실행 시점의 power-on 시간) — 이전 결과와 방금 완료한 결과를 함께 노출
  - **파티션**: 디스크별 파티션 목록, 파티션 생성 (시작/끝/파일시스템 타입), 파티션 삭제
  - **파일시스템**: 마운트된 파일시스템 목록, 파티션 포맷 (ext4/xfs/btrfs 등), 마운트/언마운트, 파일시스템 리사이즈, 확장 가능 여부 사전 검사 및 확장(expand-check/expand; LVM `/dev/mapper` 타깃 지원)
  - **LVM**: PV/VG/LV 목록 및 생성/삭제, LV 리사이즈
  - **RAID**: mdadm RAID 배열 목록 및 상세 정보, RAID 생성 (레벨/디바이스 선택), RAID 삭제, 디스크 추가/제거
  - **Swap**: 스왑 정보 조회, 스왑 파일/파티션 생성/삭제, swappiness 설정, 스왑 리사이즈 (안전성 사전 검사)
- **관련 기술**: lsblk, parted, mkfs, mount, lvm2, mdadm, smartmontools CLI

### 11. 방화벽 관리

- **설명**: UFW 방화벽, Fail2ban 침입 방지 시스템, Docker 방화벽을 웹 UI에서 관리
- **주요 기능**:
  - **UFW 방화벽**: 활성화/비활성화 토글, 규칙 목록 조회 (번호/대상/동작/소스/코멘트/IPv6 구분), 규칙 추가 (action/port/protocol/from/to/comment), 규칙 삭제
  - **열린 포트**: 호스트 포트(포트/프로토콜)마다 한 행 — 주소, UFW 규칙, Docker DNAT 컨테이너(누르면 그 컨테이너), 호스트 프로세스를 한 표로 (`GET /system/portmap`), 상태(listening/bound)와 외부 노출 위험 표시, 검색·프로토콜 필터. 무언가 듣고 있는 행(listening)에서 바로 UFW **규칙 추가**(ufw가 관리하는 호스트에서만). 예전 포트 맵 주소(`/firewall/portmap`)도 이 표로 온다
  - **Fail2ban**: 설치 상태 확인 및 원클릭 설치, **jail 템플릿** (SSH 등 사전 정의), jail 생성/삭제(설정은 원자적 temp+rename 기록)/목록·상태/활성화·비활성화/설정 변경 (maxretry/bantime/findtime)/차단 IP 해제 (unban)
  - **Docker 방화벽**: DOCKER-USER 체인 규칙 관리 (iptables; 동시 편집 직렬화, 호스트 포트를 conntrack으로 맞춰 컨테이너 주소가 바뀌어도 유지), Docker 발행 포트 표 + DNAT 매핑
  - **방화벽 로그**: 방화벽 화면의 탭이 아니라 로그 화면의 `firewall` 소스(UFW + DOCKER-USER, `/logs?source=firewall`). Fail2ban 로그도 로그 화면의 `fail2ban` 소스
  - **잠금 방지 가드**: UFW 활성화/규칙 추가/규칙 삭제 시 SSH(22) 또는 패널 포트 접근이 차단되는 변경을 사전 감지하여 HTTP 409로 거부 (`?force=true`로 우회; 비활성 상태에선 `ufw show added`로 스테이징 규칙까지 검사)
  - 입력값 검증: 포트 번호/범위, IP/CIDR 주소, 프로토콜, action, jail 이름 등 서버 측 정규식 검증
- **관련 기술**: UFW CLI (`ufw`), Fail2ban CLI (`fail2ban-client`), iptables, ss 명령어

### 12. Systemd 서비스 관리

- **설명**: 시스템 서비스(systemd unit)를 웹 UI에서 모니터링하고 제어
- **주요 기능**:
  - 서비스 목록 조회 (이름/active_state·sub_state/enabled(enabled·disabled·static·masked)/설명), 검색 + 상태 필터(all/running/failed/inactive)
  - 서비스 시작/중지/재시작, 활성화/비활성화 (부팅 시 자동 시작)
  - 서비스 로그 조회 (journalctl) + 의존성 정보 (required_by/requires/wanted_by) 동시 표시
  - **보호 유닛 가드**: sfpanel/dbus/systemd-journald 등 보호 유닛의 중지·재시작·비활성화 거부 (403, sysguard)
  - 15초 간격 자동 갱신 (탭 비활성 시 일시정지)
- **관련 기술**: systemctl CLI, journalctl, common/sysguard

### 14. 앱스토어 (App Store)

- **설명**: GitHub 레포 기반 원클릭 Docker Compose 앱 설치
- **주요 기능**:
  - **(v0.42.0) 카탈로그 in-repo 이전**: 카탈로그가 본 레포의 `appstore/` 디렉토리로 이동 — 런타임은 `raw.githubusercontent.com/svrforum/SFPanel/main/appstore/`를 fetch하므로 카탈로그 커밋만으로 캐시 TTL 내 전 패널에 반영 (구 별도 카탈로그 레포는 대체됨)
  - 앱 카테고리별 탐색 (모니터링, 보안, 미디어, 클라우드, 개발, 인프라 등)
  - 앱 검색 (이름, 설명 기반)
  - **(v0.42.0) `/appstore/:appId` 딥링크**: 앱 상세 모달을 URL로 직접 오픈 (뒤로가기 지원)
  - 원클릭 설치: Compose YAML 자동 생성 + 환경변수 폼 + `docker compose up -d`
  - **(v0.42.0) 언인스톨**: `DELETE /appstore/apps/:id` — compose down + 스택 디렉토리 제거 + 설치 마커 삭제 (파괴 확인 다이얼로그, 데이터 보존 옵션)
  - **(v0.42.0) 설치 완료 UX**: Open app(`http://<host>:<port>`)/Manage in Docker 버튼, 설치 폼에 접근 URL 미리보기, 생성 비밀번호 복사 버튼
  - 동적 환경변수 설정 (포트, 비밀번호 등 앱별 커스텀)
  - 자동 비밀번호 생성 (`crypto/rand`, 32바이트 hex) — **(v0.44.0)** `crypto/rand` 실패 시 약한 시크릿으로 진행하지 않고 설치 중단(fail-closed)
  - 캐시 영속화: SQLite `settings.appstore_cache` (1시간 TTL, 5개 동시 HTTP 요청 갱신) — 재시작 후 GitHub 재조회 없이 복원
  - 설치된 앱은 Docker Compose Stacks에서 관리 가능. 설치 경로 `<stacks_path>/<app-id>/`
  - 설치 모드: 심플 모드 (환경변수 폼) / **고급 모드** (docker-compose.yml + .env 직접 편집)
  - **고급 모드 보안**: 설치 시 비밀번호 재인증(bcrypt) + 위험 compose(privileged/pid:host/hostfs/docker.sock) 차단 (도난 JWT만으로 호스트 루트 탈취 방지), 1MB 요청 바디 캡
  - 앱 상세: README 렌더링(브랜치 자동 탐색) + 포트 사용 현황/대체 포트 제안
  - 포트/컨테이너 이름 충돌 자동 감지(409) 및 대체 포트 제안, 설치 레이스 가드(atomic mkdir) + 실패 시 자동 롤백(compose down -v)
  - SSE 기반 설치 진행률 스트리밍 (prepare/fetch → pull → start → done)
- **관련 기술**: GitHub Raw API, Docker Compose, crypto/rand, bcrypt, net/http, SSE 스트리밍

### 15. 클러스터 관리

- **설명**: Proxmox 스타일 대칭 클러스터. 2~32대 매니저 노드(와 Raft 밖의 에이전트)를 하나의 클러스터로 통합 관리
- **주요 기능**:
  - **Raft 합의 엔진**: `hashicorp/raft` + BoltDB 스토어 (임베디드, 외부 의존 없음). FSM이 JWT 시크릿, 클러스터 이름, 노드 목록(역할/주소/상태), 어드민 계정을 복제
  - **gRPC + mTLS**: 노드 간 제어 채널 (포트 3629), TLS 1.3 상호 인증, ECDSA P-256 자체 CA, 노드 인증서 자동 발급
  - **참가 토큰**: HMAC-SHA256 서명, 1회용, 시간제한 (기본 24시간). 만든 리더의 `{data_dir}/tokens.json`에 저장되어 리더 재시작은 견디지만 복제되지 않아, 리더가 바뀌면 새로 만든다. **대기 중 토큰 목록·취소**(`GET/DELETE /cluster/tokens`) — 목록은 마스킹된 값 + 짧은 핑거프린트로 리댁트(전체 토큰 미반환)하여, 잘못 발급된 초대를 사용 전에 무효화 가능
  - **하트비트 모니터링**: 2초 간격, 3단계 상태 판정 (online → suspect → offline)
  - **JoinEngine 파이프라인** (`internal/cluster/join.go`): 리더→조인노드 파이프라인을 `PreFlight` / `Execute` 두 단계로 분리
    - PreFlight: TCP 연결 → `TokenManager.Peek()`(소비 없이 검증) → 포트 확인 → IP 자동 감지 → 예상 실패 사유 사전 반환
    - Execute: 6단계 원자적 조인 (Join RPC → CA/노드 인증서 저장 → Config 업데이트 → Config 원자 저장 → DB 어드민 동기화 → `LiveActivate` 콜백으로 Manager+gRPC 서버 시작). 각 단계 실패 시 롤백 경로 명시
  - **Zero-Restart 라이프사이클**: `LiveActivate` 콜백 (`main.go`에서 주입)으로 Raft/gRPC를 프로세스 재시작 없이 활성화. 기존 `existingMgr` 파라미터로 Raft 셧다운/재시작 레이스 회피. 탈퇴/해산만 바이너리 재시작 필요
  - **IP 자동 감지** (`internal/cluster/detect.go`): Tailscale(100.64.0.0/10), 동일 서브넷 매칭, TCP 다이얼 기반 감지, 리더 주소 기반 라우팅 힌트
  - **클러스터 업데이트**: 전체 클러스터 SFPanel 업데이트 오케스트레이션 (SSE 진행률 스트리밍, 노드별 step+status 이벤트와 실패·중단 이유의 코드). 서버 목록이 각 서버의 줄에 단계(차례 기다리는 중/업데이트 중/재시작 기다리는 중/이미 최신/건너뜀/실패: 이유)를 보이고, 진행 중이라는 것은 리더의 개요(`updating`)로도 알려져 시작하지 않은 브라우저와 스트림이 끊긴 브라우저도 같은 줄을 본다
  - **노드 주소 편집·탈퇴 (인라인)**: 노드 행에서 광고 주소(advertise address) 인라인 편집(API + gRPC), 로컬 노드 행에서 클러스터 탈퇴 — 정족수 손실 시 force 오버라이드 지원
  - **(v0.47.0–v0.48.0) Cluster › Docker 스택 뷰**: 전 노드 compose 스택 집계(`GET /docker/compose/cluster-stacks` — 노드별 동시 fan-out, bounded 타임아웃, 불달 노드는 안정 에러코드 + 빈 목록) + 마스터-디테일(`/cluster/stacks/:node/:name` — 소유 노드가 URL에 포함되어 동명 스택 오타겟 방지). 어느 노드의 스택이든 그 자리에서 마이그레이션 시작 가능. 클러스터 사이드바 트리는 기본 접힘. 이 화면은 이제 없다: 모든 노드의 스택은 실행 현황(`/cluster/running`)이 보이고, 옛 주소는 그곳과 `/docker/stacks/:name?node=:node`로 간다. 집계 엔드포인트는 서버에 남아 있지만 웹은 더 부르지 않는다
  - **(v0.55.0) CA 개인키 Raft FSM 복제**: 클러스터 CA 개인키를 JWT 시크릿과 함께 FSM으로 복제하고 필요 시 디스크에 구체화 — **어떤 리더든 join 서명 가능** (issue #5: founding 노드가 아닌 리더가 join을 받으면 `ca.key` 부재로 실패하던 문제). 기존 클러스터는 키 보유 노드가 리더가 되는 시점에 자가치유
  - **(v0.55.0) 하트비트 스트림 안정화**: 리더의 메트릭-하트비트 스트림 idle timeout을 송신 주기의 3×로 결합 — 30s 송신 = 30s idle의 경합으로 분당 EOF 재접속이 반복되던 플래핑 제거
  - **(v0.53.0) WS 릴레이 keepalive**: 릴레이의 클라이언트 레그에 30s ping + auto-pong으로 read deadline 재장전 — 조용한 원격 터미널 세션이 릴레이에서 끊기지 않음
  - **(v0.49.1–3) 프록시/릴레이 수정**: stale-heartbeat 기반 사전 거부 제거(실제 gRPC/TCP 연결 성패가 진실 소스), ws-ticket은 항상 로컬 노드에서 발급(원격 노드 발급 티켓 401 방지), 프록시 응답 이중 gzip 제거
  - **에이전트** (`cluster.role: agent`): Raft 밖의 관리 대상 노드 — 투표·복제 상태·클러스터 JWT 비밀·계정·로그인·SPA 없이 노드 기능 라우트만 서비스하고, 자기 매니저가 그 에이전트의 키(복제 상태 `agent_key/<id>`)로 서명한 요청만 받는다(출발지는 루프백·매니저 주소·`cluster.agent_allowed_sources`). 가입은 `RegisterAgent` RPC — 에이전트가 만든 키의 CSR을 리더가 OU `sfpanel-agent`로 서명: `sfpanel cluster token --agent` → `sfpanel agent join` 또는 `install.sh --agent`. 모든 매니저가 에이전트를 아는 버전이어야 하고, 리더는 프록시 비밀 전환 뒤 5분이 지나야, 최대 `cluster.max_agents`(기본 100)대까지 받는다
    - 일반 요청은 gRPC `ProxyRequest`(에이전트의 gRPC 서버는 자기 매니저 목록의 매니저 인증서만 받고 자기 키로 루프백에 서명), 스트림·파일·WebSocket은 에이전트 패널 HTTPS로 직접 그 에이전트의 키로 서명해 보낸다. 키가 없거나 패널 CA를 모르면 보내지 않으며, 매니저 비밀로 서명한 헤더와 사용자 토큰·쿠키는 어떤 경로로도 에이전트에 가지 않는다
    - 30초마다 리더에 하트비트를 보내고, 응답의 리더 주소는 어느 매니저의 것이든 따르되 매니저 목록은 리더의 응답에서만 받는다(`{data_dir}/agent-state.json`) — 팔로워의 목록은 제거를 늦게 반영할 수 있다. 팔로워에게서는 그가 알려 준 리더 항목 하나만, 에이전트가 그 주소의 매니저를 모를 때 받는다(에이전트가 듣지 못하는 사이 뽑힌 리더에게 닿는 길). 리더를 모르는 매니저(선거 중·고립·자기 업데이트 중인 리더)는 바로 떠나 30초 뒤 다음 매니저로 간다. "제거됨"은 리더만 말하며, 그때 에이전트는 패널의 클러스터 쪽 리스너와 gRPC 서버를 닫고 루프백만 남긴다 → `sfpanel agent reset --yes`로 단독 패널. 운영 절차는 `cluster-ops.md`의 "Agents"
    - 매니저마다 모든 주소를 리더의 응답에서 받아 `agent-state.json`에 함께 둔다. 매니저에게는 지난번에 된 주소(`reached`, 매니저 ID별 — 그 매니저가 아직 그 주소를 둘 때만)를 먼저, 다음에 자기 망의 주소(자기 advertise가 100.64.0.0/10 대역이면 그 대역의 주소, 아니면 그 밖의 주소 — 인터페이스가 아니라 대역으로 판단), 그다음 나머지 순으로 다이얼하고, 된 주소가 바뀔 때만 파일에 쓴다. 리더는 노드 ID로 따라간다. 팔로워를 거친 가입도 리더의 주소를 같은 순서로 시도한다. 예전 상태 파일은 리더의 첫 응답 전까지 예전처럼 gRPC 주소로만 다이얼한다
  - **매니저의 여러 망** (LAN·Tailscale, 설정 없음): 매니저는 advertise 주소와 자기 Tailscale 주소(올라와 있고 루프백·`br-*`·`veth*`가 아닌 인터페이스의 IPv4 — 100.64.0.0/10 대역이거나 `tailscale*` 인터페이스의 것, 최대 8개)를 스스로 찾고(팔로워는 하트비트로 알린다), 리더가 15초 틱마다(노드당 1분에 한 번까지) 노드 기록의 `addresses`에 등록 주소부터 쓴다. 매니저 인증서는 그 주소를 모두 이름에 넣어 같은 키로 다시 발급되고(줄지 않음, CA 교체 중에는 기다림), 에이전트 패널은 매니저의 모든 주소에서 오는 요청을 `agent_allowed_sources` 없이 받는다. 리더는 모든 매니저가 온라인이고 이 기능을 아는 버전일 때만 목록을 쓴다 — 예전 매니저는 받은 기록에서 목록을 버리고, 그 스냅숏은 업그레이드 뒤에도 버린 채로 남기 때문이다
    - **닿는지 검사**: 매니저마다 60초마다(닿지 않는 에이전트가 있으면 10초 뒤) 모든 에이전트의 gRPC 포트에 TCP로만 접속해 보고(3초, 8대씩) 닿은 에이전트를 하트비트로 알린다. 결과는 3분 동안 유효하다. 이 매니저가 닿지 못한 에이전트로 가는 요청은 다이얼 없이 `502 CLUSTER_NODE_UNREACHABLE`
    - **선호 리더**: 리더는 15초 틱마다 — 보류(클러스터 업데이트·CA 교체) 중이 아니고, 선출 30초 뒤, 자기의 마지막 자동 이전 10분 뒤, 자기 도달 결과가 있고 모든 에이전트에 닿지는 않을 때 — 엄격히 더 많은 에이전트에 닿는 온라인 매니저 투표자(가장 많은 것, 같으면 이름순)에게 리더 역할을 넘긴다. 넘기기 전에 한 번 더 검사한다. 수동 `leader-transfer`는 10분 대기를 시작하지 않는다. 종료·탈퇴·클러스터 업데이트 끝의 이전도 가장 많이 닿는 매니저를 고른다. Tailscale IPv6와 두 단계 중계는 범위 밖. 운영 절차는 `cluster-ops.md`의 "Managers on more than one network"
  - **매니저 ↔ 에이전트 전환** (리더가 실행, 노드 ID·이름·라벨·가입 시각 유지): 리더는 관문을 모두 확인한 뒤 그 노드 ID와 IP에 묶인 토큰(30분)을 만들어 노드에 건넨다. 묶인 토큰은 그 노드가 그 주소에서만 쓸 수 있다
    - **전환** (`POST /cluster/nodes/:id/convert`, `sfpanel cluster convert`): 리더가 아닌 매니저만. 관문은 온라인·에이전트를 아는 버전, 남은 투표자의 정족수, 프록시 비밀 전환 정착, CA 교체 중 아님, 다른 매니저의 준비, 에이전트 자리, 에이전트로 쓸 이름·주소, CA 키. 노드는 클러스터 계정을 로컬 계정으로 맞춤 → 떠남 → 단독 설정 저장 → 매니저 파일(`ca.key`, Raft 저장소·스냅샷, `tokens.json`, `proxy-secret.json`, `ca-rotation.json`, `peers.json`/`peers.info`)과 매니저 인증서(`node.crt`·`node.key`), `.bak` 사본 삭제 → 같은 ID로 에이전트 등록 → 재시작(로컬 `admin`은 에이전트로 부팅할 때 삭제). 떠나기 전 실패는 매니저로 돌아오고, 단독 설정을 저장한 뒤의 실패(지우지 못한 파일, 거부된 등록)는 떠나기처럼 클러스터 계정으로 로그인되는 단독 패널이 되어(거부된 등록이면 클러스터 키·매니저 인증서 없음, 지우지 못한 파일이면 로그에 나온 것만 남음) 그 서버에서 `agent join`(새 노드로). 예약 백업은 지우지 않고 응답·로그로 알린다(클러스터 비밀을 담고 있음)
    - **승격** (`POST /cluster/nodes/:id/promote`, `sfpanel cluster promote`): 에이전트가 같은 ID로 매니저 가입 → 리더가 기록을 매니저 비투표자로 바꾸고 에이전트 키를 지움 → 재시작. 투표자가 되려면 리더가 그 Raft 포트(gRPC+1)에 닿아야 한다. 에이전트는 승격이 끝날 때까지 그 포트를 열어 두고 리더는 기록을 바꾸기 전에 접속해 보며, 닿지 않으면 가입을 거부해 노드는 에이전트로 돌아온다(에이전트와 리더의 로그에 이유). 가입 뒤에 닫히면 비투표자로 남고 리더 로그에 Raft의 오류가 나온다
    - 새 오류 코드 `CLUSTER_CONVERT_REFUSED`·`CLUSTER_PROMOTE_REFUSED` (관문 409, 노드의 거부 502). 운영 절차는 `cluster-ops.md`의 "Converting a manager to an agent"·"Promoting an agent to a manager"
  - **클러스터 비밀 교체** (리더가 실행, 노드 재시작 없음, `sfpanel cluster rotate …`): 아무것도 쓰기 전에 그 교체가 바꾸는 노드가 모두 온라인이고 따라가는 릴리스인지 확인하고, 막히면 `409 CLUSTER_ROTATION_REFUSED`로 기다리는 노드를 이름·이유와 함께 답한다. 상태는 `GET /cluster/rotation`(세대·지문만, 비밀 없음). 운영 순서는 전환 → JWT → 프록시 비밀·에이전트 키 → CA (`cluster-ops.md`의 "Rotating the cluster's secrets"). 화면은 Cluster › 보안(`/cluster/security`): 비밀마다 카드 한 장, 노드별 상태를 5초마다, CA는 단계 표시와 기한·중단

    | 교체 | 방식 | 끝나는 것 · 기다리는 것 |
    |------|------|------------------------|
    | JWT 키 (`rotate jwt`) | FSM `jwt_key`(세대·키)를 모든 매니저가 더 큰 세대일 때만 적용, config.yaml에 키와 세대를 한 번에 저장. `jwt_secret`은 예전 릴리스용 거울 | 모든 매니저의 액세스·갱신 토큰과 WS 티켓(갱신 토큰 삭제 → 키 교체 → 티켓 비우기). 열린 스트림은 그대로 |
    | 매니저 프록시 비밀 (`rotate proxy`) | FSM `cluster_proxy_key`의 단계 `next`(새 비밀을 받기만) → `switched`(새 비밀로 서명, 이전 비밀 2분) → `done`(5분 뒤 리더가 지움). 세대와 `proxy-secret.json` 하한으로 앞으로만 | 모든 매니저가 새 세대를 받아들였다고 알릴 때까지(기한 없음). 세션은 끝나지 않음 |
    | 에이전트 키 (`rotate agent-keys`) | 에이전트가 gRPC `RotateAgentKey`로 새 키를 받아 `agent-key-rotation.json`에 두고, 새 키의 증명으로 확인한 뒤에만 매니저들의 `agent_key/<id>`가 바뀜. 에이전트는 이전 키를 2분 더 받음 | 오프라인 에이전트는 기다리지 않음(돌아와 첫 하트비트에 옮김, 상태에 `pending`). 온라인인 이전 릴리스 에이전트는 시작을 막음 |
    | 클러스터 CA (`rotate ca`) | FSM `cluster_ca_rotation` 기록과 `cluster_ca_next_*`. `trust`(두 CA 신뢰) → `reissue`(매니저는 직접, 에이전트는 gRPC `RenewCertificate`로 새 인증서) → `promote`(이전 CA 제외) → `done`. 신뢰는 핸드셰이크마다 `ca.crt`를 다시 읽음 | 모든 노드가 온라인이어야 시작. 단계마다 노드의 보고와 리더가 하트비트 연결에서 본 인증서로 판단. `trust`·`reissue`는 기한(기본 30분)이 지나면 현재 CA로 되돌아감, `promote` 뒤에는 되돌리기 없음. 진행 중 가입·등록·전환·승격·토큰·클러스터 업데이트 거부(토큰·업데이트는 `409 CLUSTER_CA_ROTATING`) |

    계정 비밀(비밀번호 해시·TOTP 비밀·복구 코드)은 교체하지 않는다 — 운영자가 JWT 교체 뒤 비밀번호를 바꾸고 2FA를 다시 등록하고 복구 코드를 새로 만든다
  - **그룹 작업** (`/cluster/tasks`·`/cluster/task-runs`, 리더가 실행, CLI 없음): YAML 작업 하나(64 KiB, 단계 50개 — `packages`·`service`·`command`·`file`·`stack`·`reboot`·`agent`(§30), 입력값과 `{{ node.name }}`·`{{ node.address }}` 채우기, 명령에는 셸 인용)를 대상(라벨 `group`·노드 종류·노드 ID, 200대까지)에 돌린다. 순서는 에이전트를 `batch`대씩 → 다른 매니저 한 대씩 → 리더(다른 매니저 투표자에게 리더십을 넘긴 뒤, 새 리더가 실행을 이어받음). 정의와 실행 기록(최근 200개)은 FSM 설정 키(`task/`·`taskrev/`·`taskrun/`)라 어느 매니저든 같은 기록을 답하고, 새 리더는 기록된 잡 ID로 이어받아 같은 잡을 두 번 시작하지 않는다. 노드 쪽은 `/api/v1/task-jobs`(매니저·에이전트, 서명된 클러스터 호출만): 노드당 잡 하나, 명령은 일시 유닛 `sfpanel-task-<id>.service`(`RuntimeMaxSec`), 패키지는 패키지 화면의 거래, 서비스·파일·스택은 각 엔드포인트의 가드를 그대로 거친다. 기록은 노드의 `task_jobs` 표, 출력은 `/var/log/sfpanel/task-jobs/<id>.log`(최근 200개·30일). 실패한 단계는 그 노드를 멈추고(`continue_on_error` 제외) `stop_on_failure`면 다음 묶음을 시작하지 않으며, 중지는 새 단계만 막는다(강제 중지는 명령 잡과 아직 일어나지 않은 재부팅을 취소). 매니저 재부팅은 정족수가 남을 때만, 매니저를 재부팅하는 실행은 한 번에 하나(`TASK_REBOOT_BUSY`), Proxmox VE 호스트의 재부팅은 건너뜀. 확인한 단계는 미리 보기의 `plan_id`(문서·입력·대상)에 묶여, 그 뒤 바뀌면 `TASK_PLAN_CHANGED`. 실행 중에는 클러스터 업데이트·CA 교체·전환·승격이 `409 TASK_RUN_ACTIVE`, 대상이 겹치는 실행은 `409 TASK_TARGET_BUSY`. 하트비트 능력 `tasks-v1`이 없는 노드는 빠지고, 모든 매니저가 알려야 실행된다(`TASK_MANAGERS_NOT_READY`). 리더는 실행의 시작·끝을 운영자 이름으로 감사 로그에 남긴다. 성공하지 못한 노드 다시 실행하면 성공하지 못한 첫 단계부터 돈다. 운영 절차는 `cluster-ops.md`의 "Group tasks"
  - **그룹 작업 화면·Git 가져오기** (모든 서버 › 그룹 작업, `/cluster/tasks/*`): 왼쪽 목록(내장 / 내 작업 / 저장소별 Git, 검색, 실행 기록), 오른쪽에 실행 설정(입력값·대상·묶음 크기·실패하면 멈춤, [실행]은 늘 미리보기를 먼저 받음)·노드×단계 진행 표와 노드 출력(새로 고침해도 다시 붙음)·기록과 성공하지 못한 노드 다시 실행·단계 카드와 YAML 두 보기의 편집기(검증·서식은 서버, 웹에 YAML 파서 없음). Git 가져오기(`POST /cluster/tasks/import/preview`·`/cluster/tasks/import`, 리더가 처리)는 GitHub 폴더 하나(한 단계, 50개까지)의 `.yaml`·`.yml`을 브랜치의 커밋 SHA에 고정해 저장된 작업과 git blob SHA로 비교하고(새로·바뀜·그대로·너무 큼, 파일이 사라진 작업은 따로 보여 지울 수 있음) 고른 파일만 그 커밋에서 받아 읽기 전용 Git 작업으로 쓴다. 저장소·브랜치·경로가 같으면 같은 작업. [다시 받기]는 같은 창을 그 작업들의 저장소·브랜치·폴더로 채워 연다. 토큰은 요청 본문으로만 GitHub에 가고 저장·기록하지 않으며, 사용량 제한은 `429 GIT_RATE_LIMITED`(한도가 풀리는 시각을 브라우저 시계로 표시)
  - **SSH로 에이전트 설치** (`internal/feature/agentinstall`, `internal/sshexec`, `POST /cluster/agent-installs`, 그룹 작업 탭의 내장 `builtin/agent-install`, CLI 없음): 리더가 서버 1~50대에 SSH로 접속해(한 번에 1~5대, 기본 3) 에이전트를 설치하고 등록한다. 계정 하나를 모든 서버에 쓰고, 인증은 비밀번호·개인 키(+암호문)·Tailscale SSH(`none` 인증, `check` 규칙이면 확인 주소를 보여 주고 10분까지 기다림) 중 하나, root가 아니면 sudo(`sudo -S`의 표준 입력, 또는 비밀번호 없는 `sudo -n`). 서버마다 다섯 국면 — 접속(호스트 키 지문을 보여 주고 승인 전에는 로그인도 명령도 없음, 승인 뒤에는 그 키만 받음) · 사전 점검(OS·CPU·systemd·root/sudo·도구·포트·시계 30초·리더의 클러스터 포트에 닿는지·입력한 IP·기존 SFPanel·디스크, 그리고 등록과 같은 클러스터 관문 `ReadyForAgentRegistration`; 단독 패널은 전환 확인을 받음) · 설치(리더 바이너리에 든 `install.sh`를 올려 `systemd-run` 아래 `--token-file`·`--version`·`--checksums`[·`--archive`]로) · 등록(묶은 IP로 노드를 찾음) · 연결 확인(하트비트로 온라인·같은 버전, 클러스터 포트로 중계한 health, 패널 HTTPS health를 3초마다 3분까지, 그다음 `group` 라벨을 합침). 버전은 리더의 버전으로 고정하고(매니저 버전이 섞이면 `409 AGENT_INSTALL_MIXED_VERSIONS`), 리더가 그 버전의 `checksums.txt` 서명을 늘 확인한다. 온라인은 서버가 GitHub에서 아카이브를 받고, 오프라인은 리더가 받아 SSH로 올린다(릴리스가 아닌 빌드는 `SFPANEL_AGENT_ARCHIVES` 디렉터리에서만, 서명 확인 없이). 가입 토큰은 행의 IP에만 묶인 1회용(30분)으로 0600 파일로만 건네고 행이 끝나면 회수하며, 가입 주소는 대상이 100.64.0.0/10이면 리더의 Tailscale 주소다. 인증 정보는 리더 메모리에만 바이트로 두고(디스크·Raft·실행 기록·로그·감사·응답·대상의 명령 인자에 없음) 성공하면 바로, 등록된 서버가 실패하면 [다시 확인]·[되돌리기]를 위해 10분(`credentials_until`), 중지하면 바로 0으로 덮어 지운다. 등록 전 실패는 같은 SSH로 정리하고(원래 SFPanel이 없던 서버만 `uninstall --purge`), 되돌리기는 노드 제거 + 원래 SFPanel이 없던 서버의 purge — 원래 단독 패널이던 서버는 노드 제거만 한다. 기록은 그룹 작업의 실행 기록(`kind: "agent-install"`, 행 `s1`…)이라 진행 스트림·기록·중지를 그대로 쓰고, 설치 중에는 다른 설치·작업 실행·수동 리더 이전이 `409 AGENT_INSTALL_ACTIVE`, 선호 리더 이동이 보류된다. 리더가 바뀌면 새 리더는 이어받지 않고 `AGENT_INSTALL_LEADER_CHANGED`로 끝낸다. 운영 절차는 `cluster-ops.md`의 "Installing an agent over SSH", API는 `api-spec.md`의 "에이전트 설치 API"
  - **CLI 명령어**: `sfpanel cluster init/join/leave/status/token/remove/convert/promote/rotate/list/leader-transfer/reissue-cert` (`cluster token --agent`는 에이전트 토큰, `cluster rotate jwt|proxy|agent-keys|ca|abort|status`는 비밀 교체), 에이전트 쪽은 `sfpanel agent join/status/reset`
  - **웹 UI API**: 클러스터 초기화/참여/탈퇴/해산/업데이트 REST API (~15개 엔드포인트)
- **패키지 레이아웃**: `internal/cluster/` — `manager.go`, `raft_fsm.go`, `grpc_server.go`, `join.go`, `detect.go`, `tls.go`, `token.go`, `ws_relay.go` 외 다수. proto는 `proto/cluster.proto`, 생성물 `proto/cluster.pb.go` / `proto/cluster_grpc.pb.go`
- **설정 확장**: `config.yaml`에 `cluster` 섹션 (enabled, name, node_id, node_name, grpc_port, data_dir, cert_dir, advertise_address, raft_tls; 에이전트는 role, managers, agent_allowed_sources, 리더는 max_agents)
- **REST 프록시 미들웨어**: `ClusterProxyMiddleware` — `?node=X` 쿼리 파라미터로 원격 노드에 요청 투명 전달. 일반 요청은 gRPC `ProxyRequest`(30초 타임아웃), 스트리밍(SSE/`-stream` 접미사 경로)은 HTTP 직접 릴레이(5분 타임아웃)
- **WebSocket 릴레이** (`internal/cluster/ws_relay.go`): `WrapEchoWSHandler`로 터미널/로그/메트릭/Docker exec 등 모든 WS를 원격 노드로 양방향 포워딩. 메시지 타입(바이너리/텍스트) 보존, 한쪽 종료 시 전파
- **내부 프록시 인증**: `X-SFPanel-Internal-Proxy-V2` 헤더 — 타임스탬프·nonce·메서드·경로에 대한 HMAC-SHA256 (JWT 비의존, nonce 재사용 거부). 서명 비밀은 매니저가 Raft로 복제하는 무작위 비밀(`cluster_proxy_secret`). 리더는 그것을 심고 1분이 지난 뒤, 모든 멤버가 온라인이고 그 비밀을 받아들인다고 하트비트로 알려 오면 전환 시각을 기록. 그 전까지 쓰던 이전 방식(CA 인증서 SHA-256)은 전환 뒤 2분까지만 받음. 노드는 마지막으로 적용한 비밀을 데이터 디렉터리에 남겨 재시작 직후에도 이전 방식으로 돌아가지 않음. `X-SFPanel-Original-User` 헤더로 원본 사용자 전파
- **동시성 보호**: `Manager.joiningMu`(Init/Join 중복 방지), `Config.configMu`(Cluster 필드 보호), `Handler.mu` RWMutex(Manager 포인터 동기화), `Handler.OnManagerActivated` 콜백(다른 핸들러가 Manager 활성화 시 갱신)
- **클러스터 UI (한 열 메뉴)**: 단일 서버와 같은 한 열 사이드바(`Sidebar`)를 쓴다. 맨 위 서버 고르기 버튼(`ServerSwitcher` — 데스크톱 팝오버, 폰 시트)이 지금 보는 서버를 상태·역할(매니저/에이전트 그룹)·접속 중 여부·응답 없는 서버 수와 함께 보이고, 목록(`ServerList`)은 매니저 → 에이전트 그룹 → 그룹 없음 순, 검색은 늘 보인다. 메뉴는 서버 묶음 9개(터미널~디스크, 고른 서버에 작용) → `모든 서버`(실행 현황·구성도·그룹 작업·모니터링 에이전트·클러스터) → 설정. 서버를 바꾸면 보던 화면에 머물고 주소의 `?node=`를 replace로 바꾸며, `모든 서버` 화면에서 고를 때만 그 서버의 대시보드로 간다. 고른 서버는 `api.setCurrentNode`로 요청에 `?node=`를 붙이고 주소에도 남긴다(접속 중인 서버는 자기 id). 예전 2단 트리(`ClusterSidebar`·데이터센터 메뉴)와 그 저장 키는 없앴다
- **서버 목록** (`/cluster/nodes`): 클러스터의 화면. 서버마다 한 줄, 패널 업데이트, 클러스터 이름 변경·해제, 접힌 최근 기록. 리더가 없어도 줄은 남고 상태만 "알 수 없음"이 된다. 서버들의 상태와 자원은 홈(`/home`)이 보인다. 클러스터가 없는 서버는 `/cluster/overview`에서 만들기·가입
  - **WebSocket 푸시** (`/ws/cluster/overview`, v0.31.0): 세 HTTP 엔드포인트를 15초마다 폴링하는 대신, **상태 + 개요 + 최근 이벤트** 스냅샷을 소켓으로 수신. 노드당 **공유 샘플러 1개**가 로컬(Raft 복제) FSM + 이벤트 버스에서 5초마다 스냅샷을 재구성해 열려 있는 모든 대시보드로 팬아웃 — 탭별 리더 RPC 없음. 팔로워는 리더의 개요를 옮기고, 리더에 닿지 않을 때만 복제된 뷰를 `stale` 플래그로 제공. 페이지는 첫 페인트용으로 한 번 읽고 이후 소켓으로 받으며, 소켓이 조용하면 다시 읽는다
- **클러스터 업데이트 순서와 가드**: 에이전트를 물결로(`wave_size`, 기본 1 — 동시 모드는 모든 에이전트를 한 물결로) → 다른 매니저 한 대씩 → 리더. 스트림 안의 오류와 4분 안에 새 버전으로 답하지 않는 것도 실패로 보고 첫 실패에서 중단. 리더는 다른 매니저 투표자에게 리더십을 넘긴 뒤에만 자신을 업데이트 (`cluster-ops.md`의 "Update orchestration")
- **Graceful 누락 처리**: 원격 노드에 ufw/crontab/rsyslog 미설치 시 500 대신 빈 결과 반환
- **알려진 제약**:
  - 토큰은 만든 리더에만 있다 (복제되지 않음 — 리더가 바뀌면 이전 토큰은 쓸 수 없음)
  - 비클러스터 → 클러스터 마이그레이션 경로 없음 (Init/Join 신규만 지원)
  - TLS: CA 10년 / 노드 인증서 5년 TTL, 만료 자동 감시는 없음. 노드 인증서는 `sfpanel cluster reissue-cert`로 무중단 재발급 가능, CA는 `sfpanel cluster rotate ca`로 재시작 없이 교체하며 CA 교체가 모든 노드 인증서를 새로 발급한다
  - 네트워크 분할 시 Raft 안전성만 보장 (분할 뇌 자체는 막지 않음)
- **관련 기술**: hashicorp/raft, raft-boltdb, gRPC, protobuf, crypto/x509

### 16. 시스템 튜닝

- **설명**: 커널 매개변수(sysctl)를 웹 UI에서 조회하고 권장값으로 적용하는 시스템 성능 최적화 도구. 화면은 시스템 › 성능 튜닝(`/tuning`, 시스템의 다섯째 탭)이고, swappiness는 디스크 › 스왑에서도 바꿀 수 있어 두 화면이 서로 링크한다
- **주요 기능**:
  - **튜닝 상태 조회**: 네트워크/메모리/파일시스템/보안 4개 기본 카테고리 + conntrack 모듈 탑재 시 conntrack 카테고리 추가, 각 sysctl 매개변수의 현재값 vs 동적 권장값 비교
  - **동적 권장값 계산**: CPU 코어 수, RAM 용량에 따라 버퍼 크기/백로그/swappiness 등 자동 조정
  - **카테고리별 적용**: 네트워크(BBR, TCP 버퍼, 커넥션 백로그), 메모리(swappiness, dirty ratio, cache pressure), 파일시스템(file-max, inotify), 보안(SYN 쿠키, RP 필터, ICMP 제한) 선택 적용
  - **안전한 적용/확인/롤백 워크플로우**: 적용 후 60초 내 확인하지 않으면 자동 롤백 (이전 sysctl 값 + 설정 파일 복원)
  - **설정 초기화**: SFPanel 튜닝 설정 파일 제거 및 시스템 기본값 복원 (`sysctl --system`)
  - 설정 파일: `/etc/sysctl.d/99-sfpanel-tuning.conf`
- **관련 기술**: sysctl CLI, gopsutil (시스템 정보), os 파일 I/O

### 17. 감사 로그

- **설명**: 모든 상태 변경 API 요청(POST, PUT, DELETE)을 자동으로 기록하는 감사 추적 시스템
- **주요 기능**:
  - **자동 기록**: AuditMiddleware가 모든 상태 변경 요청을 비동기로 `audit_logs` 테이블에 기록
  - **기록 항목**: 사용자명, HTTP 메서드, 경로, 응답 상태 코드, 클라이언트 IP, 노드 ID, **보호 플래그(protected)**, 생성 시각
  - **클러스터 지원**: `?node=X` 원격 요청 시 노드 ID 자동 추적
  - **감사 로그 조회**: 페이지네이션 (page/limit, 기본 50건, 최대 100건)
  - **범위 삭제 + Tombstone**: `?days=N`(N일 이전) 또는 `?before=ISO8601|YYYY-MM-DD` 선택 삭제(둘 다 지정 시 400). 삭제 행위를 먼저 `protected=1` 행으로 기록(수행자/IP/노드/건수, 단일 트랜잭션) → `DELETE … WHERE protected=0`으로 보호·tombstone 행은 면역 (공격자가 흔적 제거 불가). tombstone node_id는 로컬 노드 ID 스탬프
  - **로그인 실패 기록**: 비밀번호 오류뿐 아니라 존재하지 않는 계정 시도(unknown_user)도 기록(자격증명 스프레이 추적). 비밀번호는 절대 미기록
  - **보안 예외**: 로그인/셋업 엔드포인트 본문은 기록 제외
- **관련 기술**: Echo 미들웨어, SQLite, 비동기 AsyncWriter(큐 full 시 드롭+경고)

### 18. 시스템 백업/복원

- **설명**: SFPanel 설정 데이터를 백업하고 복원하는 재해 복구 기능
- **주요 기능**:
  - **백업 구성**: `sfpanel.db` + `config.yaml` + 스택 루트(`stacks_path`, 기본 `/opt/stacks`) 하위 각 프로젝트의 compose 파일(docker-compose.yml/compose.yaml/.env)을 `.tar.gz`로 다운로드. **컨테이너 데이터/볼륨은 미포함**
  - **예약 로컬 백업**(v0.26.0): 반복 로컬 백업 활성화 (간격 단위 시간, 보존 개수) — 타임스탬프가 찍힌 `tar.gz` 아카이브(DB + config + compose 파일)를 DB 옆 `backups/` 디렉토리에 기록하고 보존 한도까지 자동 정리(prune). 백그라운드 러너(`StartBackupScheduler`)가 **10분마다** 점검해 도래 시 실행하며 마지막 실행 시각/상태/오류를 기록(`backup_schedule` 테이블, 마이그레이션 33–34). 엔드포인트: `GET/PUT /system/backup/schedule`, `POST /system/backup/schedule/run`(지금 실행), 개별 아카이브 다운로드/삭제(이름 패턴 검증으로 트래버설 차단). 유지보수 탭에 스케줄 폼·run-now·아카이브 목록(다운로드/삭제) 노출
  - **백업 파일 복원**: tar.gz 업로드 → DB/설정/Compose 파일 복원, 기존 파일 자동 .bak 백업
  - **필수 파일 검증**: sfpanel.db 미포함 시 복원 거부
  - **서비스 자동 재시작**: 복원 완료 후 재시작을 `Commander`로 동기 실행, 실패 시 self-exit하여 supervisor가 새 DB로 재기동 (stale DB 핸들로 계속 서빙 방지)
  - **클러스터 경고**: 클러스터 모드에서 백업/복원은 FSM 복제 상태(admin·jwt_secret·cluster_node)와 desync 위험 → UI에서 추가 확인 후 진행
- **관련 기술**: archive/tar, compress/gzip, multipart 업로드, systemctl

### 19. Node.js 런타임 관리

- **설명**: 패키지 관리 페이지의 개발 도구 카드 — NVM 기반 Node.js 런타임 설치 및 버전 관리
- **주요 기능**:
  - **Node.js 버전 관리**: NVM 기반 설치된 버전 목록, 버전 전환, 신규 버전 설치, 버전 삭제
  - **원격 LTS 조회**: NVM을 통해 사용 가능한 LTS 버전 목록 제공
  - AI CLI(Claude Code · Codex · Gemini)의 설치·실행은 v0.73.0에서 AI 코딩 워크스페이스(§24)로 이동했다
- **관련 기술**: NVM, SSE 스트리밍, exec.Command

### 20. Tauri 데스크톱 클라이언트

- **설명**: 크로스플랫폼 데스크톱 앱으로 원격 SFPanel 서버에 접속하여 관리
- **주요 기능**:
  - **서버 접속**: URL 입력 → `GET /api/v1/health`(5초) 검증 → `sfpanel_server_url` 저장 후 `/login` 이동
  - **연결 진단**: 환경(Tauri/Web)/대상/요청·응답·본문을 로깅하고 CORS·버전·타임아웃·주소 힌트를 분류 출력
  - **언어 선택**: Connect 페이지에서 한국어/영어 전환
  - **TauriGuard**: 서버 URL 미설정 시 자동으로 /connect 페이지로 리다이렉트
  - **크로스플랫폼**: macOS, Windows, Linux 지원 (Tauri v2)
- **관련 기술**: Tauri v2, tauri-plugin-http, Rust, WebView

### 21. 알림 시스템

- **설명**: 두 가지가 있다. **패널이 스스로 보내는 알림**은 규칙이 없다: 받을 곳 하나만 이으면 홈의 "확인할 것"과 기다리는 터미널 세션을 메시지로 보낸다. **직접 만든 규칙**은 서버마다 있는 규칙이 자기 채널로 보낸다.
- **패널이 스스로 보내는 알림**:
  - **연결** (`internal/feature/alert/connection.go`, `internal/notify/connection.go`): Telegram 대화방·Discord 웹훅·다른 웹훅 중 하나. 클러스터에 하나(Raft 설정 `alerts/connection`, `alerts/state`), 클러스터가 아니면 표 `alert_connection`. 메시지가 받아들여져야 저장되고, 비밀은 끝 네 글자만 나온다. 라우트는 `api-spec.md`의 "알림 연결 API", 옮겨지는 규칙은 `cluster-ops.md`의 "The alert connection"
  - **보내기** (`watch.go`, `watch_env.go`): 리더나 단독 패널의 고루틴 하나가 30초마다 모든 서버에 `GET /system/attention`을 묻고, `notify.Decide`가 새로 알릴 것과 풀린 것을 가리고, `notify.Compose`가 메시지(소리 나는 것 하나, 소리 없는 것 하나)로 만든다. 언제 무엇이 가는지의 표는 `cluster-ops.md`의 "What is sent, and when"
  - **끊긴 서버** (`internal/cluster/silent.go`): 3분 동안 신호가 없는 서버. 마지막 신호와 지금 리더가 된 때 중 늦은 쪽부터 세므로 리더가 막 바뀌어도 모두 끊긴 것처럼 보이지 않는다. 홈·서버 목록·알림이 이 판정 하나를 쓴다(`silent_since`). 일부러 꺼 둔 서버는 넘길 수 있다(`POST /cluster/nodes/:id/dismiss-offline`)
- **직접 만든 규칙**: 시스템 리소스 임계치 등을 지켜본다. `internal/feature/alert/` 하위 `handler.go`(REST CRUD) + `manager.go`(백그라운드 평가) + `channels/discord.go`, `channels/telegram.go`(채널 구현).
  - **규칙 타입**: 호스트 임계치형 `cpu`/`memory`/`disk` (threshold %) + 컨테이너형 `container_down`/`container_oom`/`container_restart_loop`/`container_unhealthy` (JSON condition: 패턴·count·window 초; `container_down`은 docker stop·kill·restart·compose stop처럼 요청한 정지를 기본으로 알리지 않음 — `include_intentional_stops`로 포함, `container_restart_loop`은 비정상 종료 횟수). 평가되는 타입은 이 7개뿐이고(`manager.go`의 `hostMetricRules`, `container_rules.go`의 `containerRules`), 핸들러는 다른 타입을 `ALERT_RULE_TYPE_NOT_EVALUATED`로 거부한다. v0.78.19까지 화면이 내놓던 `service`/`login`/`package`는 평가기가 없어 알림을 보낸 적이 없다(#132) — 남은 규칙은 목록에 "알림 안 함"으로 나오고 삭제만 된다
  - **알림 규칙** (`alert_rules` 테이블): 호스트형 조건 JSON `{"operator":">","threshold":90}` (연산자 `>`/`>=`/`<`/`<=`), 쿨다운(기본 300초, 동일 규칙 재발송 억제 — 컨테이너형은 규칙×컨테이너 단위, 원자적 예약으로 동시 중복 발송 차단)
  - **알림 채널** (`alert_channels` 테이블): Discord (`{"webhook_url":"..."}`), Telegram (`{"bot_token":"...","chat_id":"..."}`), **Webhook**(`{"webhook_url":"..."}`) — Slack/Mattermost incoming webhook 호환 `text` 필드 + 구조화 알림 필드(title/message/severity/timestamp)를 JSON 본문으로 POST하므로 Slack incoming webhook이나 임의의 커스텀 수신기와 동작. 홈랩 수신기가 LAN에 있는 설계 특성상 임의의 http(s) 대상을 허용(URL 형식만 검증), 전송은 공유 10초 클라이언트로 바운드. 채널 `enabled` 플래그로 토글
  - **클러스터 지원**: `node_scope` = `all` 또는 `specific`, `node_scope=specific` 시 `node_ids` JSON 배열로 대상 노드 지정
  - **심각도 수준**: info, warning, critical (`severity` 컬럼)
  - **알림 이력** (`alert_history` 테이블): 발송 시 INSERT (실제 전송 성공 채널 ID 배열만 `sent_channels`에 저장). 규칙 삭제 후에도 보존 (`rule_name` 스냅샷). 자동 정리 없음, 관리자가 UI에서 수동 삭제
  - **평가 주기**: `manager.go`가 60초 ticker로 `WHERE enabled=1` 규칙 평가 + 컨테이너 이벤트(`internal/monitor/docker_events.go`) 구독. 연결이 끊겼거나 패널이 꺼져 있던 동안의 이벤트는 다시 붙을 때 마지막에 적힌 때부터(최대 15분, Docker가 기억하는 최근 256개 안에서) 읽어 적고, 이미 적힌 것은 규칙에 다시 넘기지 않는다. 발송은 **bounded 비동기 워커 큐**로 분리 — 느린 webhook이 평가 ticker나 docker 이벤트 리스너를 막지 않음
  - **채널 테스트**: 채널 생성/편집 후 테스트 알림 발송 엔드포인트 제공
- **관련 기술**: net/http (Discord/Telegram/Webhook 전송), database/sql, 고루틴 (백그라운드 평가)

### 22. 설정

- **설명**: 계정·브라우저·서버 설정을 묶은 **5-탭 허브** — 계정 · 알림 · 업데이트·백업 · HTTPS 인증서 · 감사 로그(`?tab=` id `account`·`alerts`·`system`·`https`·`audit`). 단일 서버와 클러스터가 같은 6탭이고 범위 스위치는 없다 — 탭마다 저장되는 곳이 정해져 있다(아래 "탭과 저장 범위"). v0.41.0의 4-탭 허브(계정/시스템/알림/감사)와 시스템 탭의 성능 패널은 없어졌다: 커널 튜닝은 시스템 › 성능 튜닝으로, 터미널·업로드 값은 그 값을 쓰는 화면으로 옮겼다.
- **주요 기능**:
  - **이 브라우저** (계정 탭의 마지막 카드, 이 브라우저에만 저장): 한국어/영어(i18next; Tauri는 연결 서버 해제), 테마(라이트/다크/시스템)
  - **계정** (모든 서버 공통 — 클러스터에서는 FSM으로 복제되는 admin 행): 비밀번호 변경(**(v0.54.0)** 최소 12자 + 공용 비밀번호 denylist 거부, 확인 일치); 2FA(TOTP) — 설정 시작 → **QR(qrcode.react 클라이언트 렌더링)** + 시크릿 → 6자리 검증 → 활성화, **비활성화(비밀번호 + 현재 TOTP 코드 재확인, `DELETE /auth/2fa`)** — 세션만 탈취한 공격자가 2FA를 다운그레이드하지 못하도록 현재 TOTP 코드를 요구하며, 비활성화 시 복구 코드도 함께 폐기(2FA 없이는 무의미하므로 재활성화 시 새 출발)
    - **2FA 복구 코드**(v0.34.0): 인증기를 분실해도 로그인할 수 있는 1회용 코드 세트 생성(`POST /auth/2fa/recovery`, 2FA 활성 상태 필수; 평문은 생성 시 1회만 표시). 로그인 화면에서 "복구 코드로 로그인" 시 TOTP 필드가 복구 코드 필드로 전환되고 유효 코드는 사용 시 소비됨. 코드는 **SHA-256 해시**로 저장(고엔트로피라 bcrypt 불필요, 로그인 경로 빠른 비교)되고, 클러스터 어드민의 경우 **Raft FSM으로 복제**(마이그레이션 35 + `CmdSetRecoveryCodes`) — 계정 레코드와 분리되어 비밀번호/TOTP 변경이 복구 코드를 지우지 않음. 로컬 계정은 `admin.recovery_codes` 컬럼에 저장. 클러스터 어드민 코드 소비는 리더 쓰기이며, 팔로워에서의 복구 로그인은 재사용 가능 코드를 위험에 빠뜨리지 않도록 "리더 노드 사용" 힌트와 함께 거부
  - **업데이트·백업** (`system`, 서버마다 — `?node=`의 서버): 패널 업데이트(체크 + SSE 스트리밍 실행), **백업**(§18): 예약 백업의 상태와 켜기, 목록, 복원
    - **업데이트 무결성 검증**: 릴리즈의 `checksums.txt`를 **Cosign keyless(Sigstore) 서명**으로 먼저 검증(인증서가 정식 레포의 `release.yml` 워크플로우/태그에 핀)한 뒤, 거기서 파싱한 **SHA-256** 해시로 다운로드 아카이브를 대조. `SignatureRequiredSince` 컷오프 이후 릴리즈는 `.sig`/`.pem` 자산이 없으면 업데이트를 거부(공격자가 서명 자산을 삭제해 SHA-only로 다운그레이드하는 공급망 공격 방지). 컷오프 이전 구버전은 1회성 업그레이드 경로를 위해 SHA-256 단독 검증으로 폴백
  - **HTTPS 인증서** (서버마다): 그 서버의 CA를 지금 든 기기에 설치하는 법(받기 단추와 Android·iPhone·Windows·Mac의 순서)이 먼저, 인증서의 내용은 ‘자세히’ 안에. 지문은 둘이다: **이 서버가 보내는 인증서**(SFPanel 앱이 처음 연결할 때 보여 주는 값)와 **설치하는 인증서**(CA). HTTP로 열린 패널에는 켜는 법, 앞에 프록시가 있거나 직접 넣은 인증서면 그 사실을 적는다(`server.tls`, 각 노드가 자기 CA를 가진다)
  - **옮긴 설정**: 임시 셸 자동 종료(`terminal_timeout`, 0–1440분, 0 = 닫지 않음)는 터미널 › 도구·계정으로, 최대 업로드 크기(`max_upload_size`, 1–1024 MB, 기본값 1024가 최댓값)는 파일 관리 › 업로드 ▾로 옮겼다 — 여전히 서버마다의 `settings`이고 `?node=`를 따르며, 범위 밖 값은 화면이 보내기 전에 거절한다(서버도 400 `INVALID_VALUE`로 거절). sysctl 튜닝은 시스템 › 성능 튜닝(`/tuning`, §16)으로 옮겼다. 업데이트·백업 탭 아래에 한 릴리스 동안 옮긴 곳으로 가는 링크(클러스터에서는 그 서버의 `?node=`)가 남는다
  - **알림**: 위는 **알림 받을 곳** — 패널이 스스로 보내는 알림의 연결 하나(모든 서버 공통, §21). 봇 토큰 → 봇에게 말 걸기(대화방은 저절로 찾는다) → 시험 메시지의 순서로 잇고, 이은 뒤에는 무엇을 알릴지, 세션의 끝을 알리는 기준(2·10·30분), 언어와 링크 주소를 바꾼다. 알릴 수 없는 것도 매니저 수로 적는다. 아래는 **직접 만든 규칙**(서버마다): 규칙 CRUD, 규칙이 보내는 채널(Discord/Telegram/Webhook) CRUD + 테스트, 이 규칙들이 보낸 기록. 규칙도 채널도 없으면 한 줄과 [규칙 만들기]뿐이다
  - **감사 로그** (서버마다): 감사 로그 조회/삭제 (§17)
  - **탭과 저장 범위**: 두 모드 모두 5탭 — 계정 · 알림 · 업데이트·백업 · HTTPS 인증서 · 감사 로그. 계정(비밀번호/2FA)은 FSM 복제 admin 행, 그 탭의 언어·테마는 브라우저, 알림은 연결만 모든 서버 공통이고 규칙은 서버마다, 나머지 셋은 서버마다(`?node=`). 클러스터 모드에서는 화면 위 범위 줄이 탭마다 저장되는 곳을 말한다. 옛 `?scope=node` 주소는 같은 탭으로 replace된다(`?scope=node` → `?tab=system`)
  - 키-값 설정 저장 (SQLite `settings` 테이블, UPSERT)
- **관련 기술**: i18next, bcrypt, TOTP (pquerna/otp), SQLite

### 23. 공통 UX (cross-cutting)

캠페인(v0.30.0–v0.37.0)에서 여러 모듈에 걸쳐 일관되게 적용된 UX 개선. 특정 기능이 아니라 패널 전반의 상호작용 품질에 영향.

- **스타일 확인/입력 다이얼로그**: 모든 네이티브 `window.confirm()`을 온브랜드 확인 다이얼로그로 교체(`useConfirm()` 훅 + 앱 레벨 `ConfirmProvider`, 클러스터·디스크·도커·파일·알림·보안·백업·튜닝·감사·WireGuard·compose 헬스체크 컴포저 등 ~22 호출부; 파괴적 액션은 빨간 확인 버튼). 남아 있던 `window.prompt()`(2FA 비활성화 비밀번호, 앱스토어 고급 설치 재인증)도 마스킹 비밀번호 필드를 갖춘 `usePrompt()` 다이얼로그 + `PromptProvider`로 교체
- **type-to-confirm 게이팅**: 비가역 작업은 파괴 버튼 활성화 전에 정확한 디바이스/배열/클러스터 이름을 직접 타이핑해야 함 — **디스크 포맷**, **파티션 삭제**, **RAID 배열 삭제**, **클러스터 해산(disband)**에 적용. 오클릭으로 데이터 손실 불가
- **로딩 스켈레톤 + 명시적 에러 상태**: 컨테이너/서비스/프로세스/cron/방화벽 규칙/도커 이미지·볼륨·네트워크 목록 페이지가 **로딩**(스켈레톤 플레이스홀더), **로드 실패**(메시지 + Retry 버튼의 인라인 에러 블록), **실제 빈 상태**(빈 상태)를 구분 — 이전에는 삼켜진 fetch 오류가 빈 목록과 동일하게 보였음. 스켈레톤은 최초 로드에만 표시(백그라운드 갱신 시 기존 행 위로 깜빡이지 않음)
- **모바일 카드 폴백**: 넓은 데이터 테이블(**감사 로그**, **알림 이력**, **방화벽 포트맵**)이 작은 화면에서 가로 오버플로 대신 라벨/값 **카드 목록**으로 접힘(`hidden md:*`; 데스크톱 테이블은 동일한 필터/페이지네이션 행을 동일 배지·링크·액션으로 렌더)
- **(v0.41.0) 모바일 정합**: 페이지 가로 오버플로 격리, 상세 다이얼로그 `min-w-0` 전파, visualViewport 추적으로 소프트 키보드가 터미널 입력을 가리지 않음
- **(v0.46.0) 클립보드 폴백**: 비보안 컨텍스트(plain HTTP)에서도 동작하는 공용 `copyText()` 헬퍼(`web/src/lib/utils.ts`)로 복사 버튼 통일
- **(v0.53.0) 다크모드 + 시맨틱 토큰 스윕**: `.dark` 팔레트 활성화(light/dark/system, OS 추종 + pre-paint 인라인 스크립트), 하드코딩 hex를 시맨틱 토큰으로 정리
- **(v0.53.0) 키보드 접근성 스윕**: 전 인터랙티브 표면 focus-visible 링, 아이콘 전용 컨트롤 aria-label(기존 i18n 키 재사용), 클릭 전용 행/셀 keyboard-operable(role/tabIndex/Enter·Space), hover-전용 행 액션 포커스 시 표시

### 24. 터미널 tmux 세션 엔진 (셸 · Claude · Codex · Gemini)

- **설명**: (v0.73.0) Claude Code · Codex · Gemini CLI와 로그인 셸을 패널이 관리하는 tmux 세션으로 띄우고 브라우저를 그 세션에 붙인다. 브라우저를 닫아도 세션은 계속 돌아간다. **(v0.76.0)** UI는 터미널 페이지(§3, `/terminal`) 하나로 합쳐졌고 옛 AI 코딩 페이지(`/ai`)는 리다이렉트다 — 이 절은 그 엔진(API `/api/v1/ai/*`, `/ws/ai/attach`, 이름 그대로)을 설명한다
- **주요 기능**:
  - **영속 세션**: 계정별 tmux 서버(`-S /run/sfpanel/ai/<uid>/sfpanel`)를 `systemd-run --unit=sfpanel-ai-<uid> --collect --uid=<계정> --gid=<gid> -p Type=forking`으로 PID 1이 띄우는 transient **서비스**로 만들어 패널 재시작에도 생존(`persistence: service`). scope가 아니라 service인 이유: scope는 호출자를 fork하므로 패널의 마운트 네임스페이스(v0.78.11까지 설치된 유닛의 `PrivateTmp`)와 환경변수를 물려받고, 패널이 재시작하면 살아남은 세션의 `/tmp`가 사라진다. 같은 이유로 소켓도 `/tmp`가 아닌 `/run` 아래에 둔다(패널이 root가 아니면 상태 디렉터리 아래). 두 번째 세션부터는 같은 소켓에 `new-session`만 보낸다. systemd-run이 없거나 패널이 root가 아니면 `setsid`만 적용되어 패널 재시작 시 종료(`process`). 살아있는 세션 최대 20개
  - **tmux 3.2 이상 필요**: 패널이 인라인으로 주는 옵션 집합(`window-size latest` 등)의 하한 = Ubuntu 22.04 / Debian 12. 그보다 낮으면 생성·재시작을 `TMUX_MISSING`(503)으로 거절하고 요구 버전과 발견 버전을 함께 알린다. 버전을 파싱하지 못하면 막지 않는다
  - **세션 상태**: `working` · `waiting` · `shell`(도구 종료, 셸 프롬프트) · `ended`(tmux 세션 없음), 그리고 왜 기다리는지(`reason`: 승인·질문·오류·차례 끝·벨·조용함)와 언제부터인지, 그 뒤로 누가 보았는지. 이름 변경 · 다시 실행 · 다시 시작 · 종료 지원
  - **도구가 알리는 상태**: 짐작하지 않고 도구에게 듣는다. Claude Code(2.1.335 이상)는 `--settings`로 넘긴 훅이 사건마다 패널 실행 파일의 `session-event`를 세션의 계정으로 실행하고, 그것이 상태 낱말과 시각을 자기 tmux pane의 옵션에 적는다 — 새 주소도 비밀값도 없고, 프롬프트·답변·명령은 어디에도 남지 않는다. Codex는 그런 사건이 없어 차례 끝과 승인 대기에 벨을 울리게 하고(`-c tui.notification…`), tmux의 `alert-bell` 훅이 울린 때를 적는다. 목록은 원래 하던 `list-windows` 한 번에 이것을 함께 읽는다. 둘 다 아닌 세션(Gemini, 업데이트 전에 시작한 세션, 훅을 넘기지 못한 Claude Code, 창에서 손으로 시작한 것)은 출력으로 짐작하고 `reports: false`로 그렇다고 말한다. 답했는지는 사람이 친 키로만 안다: 승인 창을 열어 보거나 마우스를 움직인 것은 답이 아니다. 일하다가 죽임을 당한 도구(메모리 부족)는 셸이 아니라 `error`다. 판정 순서와 옵션 이름은 api-spec § `GET /ai/sessions`
  - **기다리는 세션 모으기** (`ai.Handler.AttentionSessions`): 이 서버에서 기다리는데 아무도 보지 않은 세션, 일하는 중인 수, 그리고 상태를 짐작만 하는데 도구를 다시 실행하면 알 수 있는 수. tmux가 3초 안에 답하지 않은 계정은 "세션 없음"이 아니라 오류이고, 어느 행도 종료로 표시하지 않는다
  - **멈춰 둔 도구**: Ctrl+Z로 멈춘 도구 곁에 셸이 뜨고, `fg`를 치거나 그 셸을 나가면 같은 프로세스가 돌아온다(전에는 래퍼의 bash가 그것을 끝내 버렸다). 도구가 시작하는 중에 누른 Ctrl+C도 세션을 닫지 않는다
  - **계정별 실행**: 허용 목록은 패널 계정 + uid ≥ 1000 로그인 계정. 다른 계정은 `runuser -u <계정> --`로 실행하고 CLI 설치 상태·버전도 그 계정의 대화형 로그인 셸(`bash -lic`) 기준으로 조회 — 계정이 `.bashrc`에서 PATH에 붙이는 줄(nvm 등)은 비대화형 셸이면 그 앞에서 빠져나가기 때문이다. `~/.local/bin`(Claude 설치 위치)은 `/etc/skel/.profile`만 PATH에 붙이고 root의 기본 `.profile`·`.bashrc`는 붙이지 않으므로, 조회와 세션 래퍼 모두 시작 파일을 읽은 뒤 그 디렉터리가 있으면 PATH 맨 앞에 직접 둔다(계정의 dotfile은 고치지 않는다)
  - **프로파일(도구 설정 디렉터리)**: 같은 CLI로 계정을 여러 개(개인/업무 OpenAI, 고객사별 Anthropic) 쓰기 위해 세션마다 설정 디렉터리를 고른다 — Codex `CODEX_HOME`, Claude Code `CLAUDE_CONFIG_DIR`. 각 CLI는 설정 디렉터리 한 곳에 자격증명 한 벌만 두므로 이것이 유일한 방법이다. 프로파일은 `<계정 홈>/.sfpanel-ai/<도구>/<이름>`(0700, 실행 계정 소유)이고 클라이언트는 이름만 보낸다(`/tmp` 아래가 아닌 이유: Codex가 임시 디렉터리에 헬퍼 바이너리 만들기를 거부한다). 기본 프로파일 = 도구 자신의 디렉터리(`~/.codex`·`~/.claude`)이며 환경변수를 **아무것도** 설정하지 않아 v0.73.0과 동작이 같다. 변수는 세션을 만드는 `new-session -e` 한 쌍으로만 실린다 — tmux는 클라이언트 환경을 세션에 복사하지 않으므로 프로세스 환경(`env -i …`·`systemd-run --setenv=`)에 실으면 그 값이 tmux 서버의 전역 환경이 되어 이후 '기본'으로 만든 세션까지 조용히 같은 프로파일로 돌아간다. 생성은 빈 디렉터리 하나를 만드는 것뿐 — 로그인은 세션 안에서 CLI 자신의 흐름으로 하고, 패널은 자격증명 파일을 열거나 읽거나 복사하지 않는다. 삭제는 살아있는 세션이 그 프로파일을 쓰고 있으면 `AI_PROFILE_IN_USE`(409)로 거절하고, 경로의 어느 단계도 심링크를 따라가지 않는다. Gemini는 설정 디렉터리 override를 검증한 바 없어 제외 (세션의 프로파일 열 = 마이그레이션 37)
  - **CLI 설치/업데이트**: Claude는 공식 install.sh, Codex/Gemini는 `npm install -g <pkg>@latest` — 둘 다 SSE 스트리밍. 최신 버전은 Claude 릴리스 채널/npm 레지스트리에서 1시간 캐시로 조회해 업데이트 여부를 표시
  - **브라우저 접속**: `/ws/ai/attach?session_id=<id>`가 `tmux attach-session`을 PTY로 띄우며, 붙기 전에 `capture-pane` 스크롤백을 한 프레임 먼저 보낸다. 소켓이 끊겨도 세션은 유지
  - 노드 로컬 기능 — 세션 표(`ai_sessions`, 마이그레이션 36)는 FSM 복제 없이 노드별로 보관하고, 다른 노드는 `?node=`로 조회
- **관련 기술**: tmux, systemd-run, runuser, creack/pty, SSE 스트리밍, SQLite
- **관련 문서**: `docs/specs/api-spec.md` § AI 워크스페이스 API, `docs/specs/websocket-spec.md` § 7 `/ws/ai/attach`

---

### 25. 패널 HTTPS (`server.tls`, v0.64.0+)

- **설명**: 패널이 스스로 HTTPS를 제공한다. `install.sh`가 **신규 설치에서만** 켜며, 기존 `config.yaml`은 건드리지 않는다(기존 설치는 운영자가 켤 때까지 HTTP 유지, 역방향 프록시 구성은 그대로).
- **관리 모드(기본)**: `internal/paneltls`가 로컬 CA를 만들고 패널 인증서를 발급한다(`server.tls.dir`, 기본 `/etc/sfpanel/tls`). **CA 10년, 인증서 1년** — 기기에 설치하는 것은 CA이므로 CA가 오래 가고, 인증서는 플랫폼의 398일 상한 아래로 유지한다. 인증서는 부팅 시 만료 90일 전부터 갱신되고, 호스트 주소가 바뀌면 재발급된다(CA는 그대로라 기기에는 한 번만 설치). CA는 설정 → 시스템에서 내려받는다.
- **운영자 지정 모드**: `cert_file` + `key_file`(+ 루프백 검증용 `ca_file`)을 지정하면 패널은 아무것도 만들지 않고, 파일을 읽지 못하면 **시작하지 않는다**(엉뚱한 자체 인증서로 대신 서비스하지 않음).
- **SAN**: localhost, 호스트명, 루프백 주소, 안정적인 인터페이스의 모든 주소, 그리고 `/etc/hosts`에서 호스트명을 부르는 줄의 다른 이름(FQDN 등. localhost 계열과 평범한 DNS 이름이 아닌 것은 제외 — x509가 거부하는 이름은 패널을 시작하지 못하게 한다). Proxmox VE와 debian-installer는 FQDN을 `/etc/hosts`에만 적는다. Docker가 프로젝트마다 만드는 `br-*`·`veth*`는 제외한다.
- **HSTS 없음**: CA를 아직 설치하지 않은 기기의 "그래도 계속" 경로를 막지 않기 위해 의도적으로 보내지 않는다.
- **주의**: 켜면 origin이 바뀌므로(`http://` ↔ `https://`) 세션과 origin별 `localStorage`가 초기화된다. 평문으로의 리다이렉트는 없다.
- **클러스터**: 노드마다 자체 CA를 운영하고, 피어는 FSM을 통해 서로의 CA를 신뢰한다.

### 26. Compose 안전 검사 2단계 (v0.77.0+)

- **설명**: 스택 편집기가 패널 자체 앱스토어 앱(docker.sock을 쓰는 dozzle·portainer·traefik 등)까지 거부하던 문제를 두 단계로 나눠 해결했다.
- **차단(해제 불가)**: 패널 자신의 비밀이 있는 경로 — `/etc/sfpanel`(JWT 서명 비밀·클러스터 CA 키), `/var/lib/sfpanel`(DB), `/root/.ssh`, `/etc/sudoers.d` — 의 마운트. 어떤 확인으로도 풀리지 않는다.
- **확인 후 허용**: docker.sock, 호스트 네임스페이스(`network_mode: host`·`pid: host`), capabilities, 장치 전달, seccomp 해제 등. 저장 시 목록을 보여주고 `acknowledge_risks`로 확인하면 진행한다.
- **검사 지점**: 편집기 저장(본문), 배포 직전(`docker compose config`로 **해석된** 설정 — `.env` 변수로 들어오는 경로까지), 앱스토어 설치(`.env`에 들어가는 저장 경로 포함), 컨테이너 직접 생성(`volumes`·`network`).
- **범위**: 서비스 볼륨뿐 아니라 최상위 `secrets:`/`configs:`의 `file:`, 이름 있는 볼륨의 `driver_opts.device`까지 본다. 경로는 정규화(`path.Clean`, `/var/run`→`/run`) 후 비교한다.

### 27. 네트워크 드라이브 (v0.63.0+)

- **설명**: SMB/CIFS·NFS 공유를 fstab에 등록해 마운트한다. 진실의 원천은 `/etc/fstab` 하나이며, 패널이 만든 항목은 `# sfpanel-netshare` 마커로 구분하고 손으로 쓴 항목은 읽기만 한다.
- **주요 기능**: 등록·마운트·언마운트·제거, 등록 전 접속 테스트, 호스트가 내보내는 공유 검색, `cifs-utils`/`nfs-common` 설치 확인·설치. SMB 비밀번호는 fstab이 아니라 0600 자격증명 파일에 둔다. 부팅을 막지 않도록 `nofail`로 등록한다. 부팅 때 연결하지 못한 드라이브(systemd 마운트 유닛이 `failed`)는 패널이 1분에서 15분 간격으로 다시 연결한다. 일부러 끊은 것, `noauto`, 폴더에 파일이 있는 것은 건드리지 않는다.
- **관련 엔드포인트**: `/api/v1/disks/network-shares/*` (api-spec.md § 네트워크 공유 API)

### 28. Android 앱 (android-v0.1.x ~ v0.3.1)

- **설명**: 패널 웹 UI를 감싸는 Android 앱(Android 8.0 이상). 패널 릴리스와 별도로 `android-v*` 태그로 배포되며, 서명된 APK와 체크섬이 GitHub 릴리스에 올라간다. 같은 APK가 Latest 서버 릴리스와 이후 서버 릴리스에도 첨부된다(`scripts/attach-android-apk.sh`).
- **주요 기능**: 여러 서버 저장, 서버별 인증서 지문 확인 후 신뢰 저장(사설 CA), 로그인 상태를 서버별로 암호화 보관, 앱 내 업데이트 확인.
- **터미널 키 바**: 방향키·Esc·Tab·Enter와 Shift/Ctrl/Alt 조합키를 항상 표시하고, 조작 패널에 이동·조합키·출력 도구를 둔다. 키보드가 열리면 상단 바를 접고 키 높이를 줄이며, 가로 화면에서는 한 줄로 배치한다(0.1.5).
- **패널 메뉴·서버 이름 (0.2.0)**: `전체 기능` 시트가 패널이 페이지에 내놓는 메뉴(`window.__sfpanel`, frontend-spec.md § Android 앱 브리지)를 그린다 — 클러스터는 지금 서버의 화면들(그 서버 이름 아래) → `모든 서버`(실행 현황·구성도·그룹 작업·모니터링 에이전트·클러스터) → 설정, 단일 서버는 머리 없는 12개, 검색은 탭까지(`프로세스` → `시스템 › 프로세스`), 지금 화면의 항목은 그 탭에 있을 때도 표시. 메뉴를 내놓지 않는 예전 서버에서는 앱의 15개 목록. 상단 제목은 클러스터에서 지금 보는 서버의 이름(단일 서버·예전 패널은 저장한 연결 이름), 터미널에서는 ` · 터미널`을 붙인다. 시트 아래 `내 서버`는 `연결 목록`(앱 첫 화면의 `내 서버`·`서버 연결하기`는 그대로). 여전히 `JavascriptInterface` 없이 `evaluateJavascript`로 읽고, `/`로 시작하되 `//`로 시작하지 않고 `\`·제어 문자가 없는 경로만 따른다.
- **시작 화면 (0.3.1)**: 홈·터미널·대시보드. 홈은 주소 `/`로 저장하므로 패널이 자기 첫 화면으로 보낸다(0.109.0부터 `/home`, 그 전에는 `/dashboard`) — 앱은 패널 버전을 묻지 않는다. 고른 적이 없으면 홈이다. 앱은 주소로 로그인이 끝난 것을 안다: `/login`·`/setup` 다음의 첫 주소. 0.3.0까지는 정확히 `/dashboard`만 그렇게 읽었으므로 패널은 로그인 뒤 `/dashboard`를 거쳐 목적지로 바꾼다(frontend-spec.md).
- **연결 (0.3.1)**: 스킴도 포트도 없는 IPv4 주소, 점 없는 이름, `.local` 이름은 3628로 연결한다. http로 물었는데 패널이 HTTPS면(400과 Go의 문구, 또는 https로 가는 3xx) HTTPS로 다시 연결할지 묻는다.

### 29. Proxmox VE 호스트 (PVE 8 / 9)

- **설명**: Proxmox VE 호스트에 직접 설치한 패널이 호스트 OS 기능은 그대로 쓰되, 하이퍼바이저와 게스트를 망가뜨릴 수는 없게 한다. VM·CT, PVE 스토리지, pve-firewall 규칙의 관리는 범위 밖이다.
- **판별**: `internal/common/platform`이 프로세스당 한 번 판별해 캐시한다(`platform.Get()`). PVE의 `/etc/os-release`는 Debian의 것(`ID=debian`)이라 `pve-manager` 패키지가 설치(`ii`)돼 있는지로 판단한다(`dpkg-query -W -f='${db:Status-Abbrev} ${Version}' pve-manager`). `/etc/pve`는 pmxcfs가 돌 때만 있어 근거가 되지 않는다. 네트워크 스택(netplan / ifupdown2 / ifupdown / NetworkManager), journald 전용 여부(`/var/log/syslog` 없음), resolv.conf의 소유자도 함께 기록한다. 호스트 정보의 `platform_name`은 "Proxmox VE 9.2.3 (Debian 13)"처럼 보인다.
- **읽기 전용**: 네트워크(ifupdown2 브리지 — `:8006` → 노드 → 시스템 → 네트워크로 안내, 쓰기는 `NETWORK_READ_ONLY`)와 방화벽(ufw 대신 pve-firewall 상태를 보여 주고, ufw 변경은 `FIREWALL_MANAGED_BY_PVE` — 호스트에서 ufw가 이미 켜져 있으면 허용).
- **거부·확인**: 호스트에 Docker 설치(`DOCKER_ON_PVE`, 이미 있는 Docker는 그대로 관리), 노드 필수 유닛의 중지·비활성화(`SERVICE_PROTECTED`)와 그 밖의 PVE 서비스의 이름 입력 확인(`SERVICE_CONFIRM_REQUIRED`), VM 프로세스와 보호 프로세스에 대한 시그널(`PROCESS_IS_GUEST`, `PROCESS_PROTECTED`), 게스트 볼륨·부트 파티션 변경(`DISK_GUEST_VOLUME`, `DISK_BOOT_PARTITION`). 코드 전체는 api-spec.md § 호스트 보호 코드.
- **PVE 방식**: 전체 업그레이드는 `dist-upgrade`로, 구독 없는 엔터프라이즈 저장소의 401은 실패가 아니라 경고(`APT_REPO_UNAUTHORIZED`)로, 튜닝은 bridge-nf·ip_forward·conntrack을 PVE에 맡긴다.
- **설치·클러스터**: `install.sh`는 PVE에서 ufw를 권하지 않고, `pve-firewall status`가 `enabled`이면 `cluster.fw`에 넣을 규칙을 출력한다(설치 스크립트 절 참고). PVE에는 sudo가 없으므로(root가 관리자) 설치 스크립트와 클러스터 CLI는 sudo가 없는 호스트에서 출력하는 명령에서 sudo를 빼고, `sfpanel cluster token`과 토큰 화면은 참가 명령을 sudo 없는 형태로도 보여 준다.
- **인증서**: PVE 설치 프로그램은 FQDN을 `/etc/hosts`에만 적으므로 패널 인증서 SAN에 그 이름을 넣는다(§25).

### 30. 모니터링 에이전트 (Zabbix · Wazuh)

- **설명**: 클러스터의 서버들에 Zabbix Agent 2와 Wazuh 에이전트를 배포하고, 서버마다 에이전트가 실제로 자기 서버(Zabbix 서버·Wazuh 매니저)에 붙어 있는지 보여 준다. 연결값은 클러스터에 하나(복제 상태의 `agents` 키, 쓰기는 리더)이고, 화면은 `모든 서버 › 모니터링 에이전트`(`/agents`, 클러스터만 — frontend-spec.md § Agents; 이름은 클러스터의 SFPanel 에이전트 서버와 섞이지 않게), 편집기의 단계 종류 이름은 `모니터링 에이전트 배포`, 배포는 그룹 작업의 내장 `builtin/zabbix-agent`·`builtin/wazuh-agent`(단계 종류 `agent`, `stop_on_failure: false` — 한 대가 실패해도 나머지는 계속)다. CLI는 없다. 코드는 `internal/serveragents`(연결값 검사, 설정 파일·상태 파일·로그 읽기)와 `internal/feature/serveragents`(상태, 배포, 라우트).
- **하지 않는 것**: 받는 쪽 확인(Zabbix 템플릿이 붙었는지, Wazuh 그룹 정책이 내려왔는지 — 서버 API를 붙이는 다음 일), Zabbix PSK/TLS 암호화, Wazuh 등록 비밀번호(`authd.pass`), 에이전트 제거·버전 올리기·시작/정지 버튼, Windows와 다른 에이전트, Zabbix 서버나 Wazuh 매니저 자체의 설치·운영.
- **연결 판정** (에이전트 쪽에서 보는 것만): 서비스가 `active`라는 것은 연결이 아니다 — 서비스가 돌면서 몇 달 동안 없어진 서버를 가리키는 에이전트도 `active`다. 화면은 `connected`만 초록으로 칠하고 "실행 중"은 색 없는 글자로 둔다. 다시 읽기가 실패해 앞서 읽은 답을 보이는 동안에는 연결 표시를 모두 흐리게 하고 언제 읽은 값인지 적는다 — 그사이 떨어진 에이전트를 "연결됨"으로 두지 않는다. 서비스는 `inactive`·`failed`만 "멈춤"이고, 시작·다시 읽는 중과 알 수 없는 상태는 그렇게 말한다. `GET /agents/status`는 화면이 서버마다 `?node=`로 묻고 그 서버가 자기 것을 읽어 답하며, 아무것도 바꾸지 않는다.
  - Zabbix는 에이전트가 연결을 보고하지 않으므로 둘을 함께 본다: 그 서버에서 ServerActive(포트가 없으면 10051)로 3초 안에 TCP 연결이 되는지, 그리고 설정의 `LogFile`(없으면 에이전트 기본값 `/tmp/zabbix_agent2.log`)의 마지막 64 KiB에서 마지막 시작 뒤의 active check 줄 — 지금 로그에 시작 줄이 없고 logrotate가 옮긴 `<LogFile>.1`에 있으면 그것을 앞에 붙여 읽는다. 닿지 않으면 `unreachable`, 닿지만 서버가 이 호스트를 모르면(`host [...] not found` — 자동 등록이 아직 안 됨, 서버 API 없이 얻는 유일한 받는 쪽 신호) `not_registered`, 닿지만 check가 실패하면 `failing`, ServerActive가 주소 하나가 아니거나 읽을 로그가 없으면(`LogType=system` 등) 추측하지 않고 `unknown` — 로그 없이는 붙었다고 하지 않는다
  - 로그 줄은 실제 에이전트(7.0.32 벤더·7.0.22·7.0.10 배포판)가 쓴 것을 기준으로 읽는다(`internal/serveragents/testdata/agent2-log`). 에이전트는 상태가 바뀔 때만 쓴다: 거절은 `no active checks on server [...]: host [...] not found`와 `active checks on server started to fail`(같은 거절이지 연결 실패가 아님), 그 끝은 `active checks on server are active again`, 닿지 못함은 `cannot connect to [...]`와 다음 줄 `… started to fail`, 그 끝은 `… is working again`. 7.0.10만 거절을 갱신(`RefreshActiveChecks`, 기본 5초)마다 되풀이하고 받아들여지면 아무것도 쓰지 않으므로, 되풀이하던 마지막 거절이 갱신 간격의 세 배보다 오래되면 붙은 것으로 본다
  - Wazuh는 에이전트가 5초마다 다시 쓰는 `/var/ossec/var/run/wazuh-agentd.state`의 `status`(`connected`·`pending`·`disconnected`)와 `last_keepalive`. 파일이 없으면 `never`, 2분 넘게 바뀌지 않았으면 `stale`
  - 서비스가 `active`가 아니면 둘 다 `not_running` — 다만 시작·다시 읽는 중(`activating`·`reloading`)은 멈춘 것이 아니라 `unknown`(Wazuh는 처음 붙은 몇 초 뒤 매니저의 공유 설정 때문에 스스로 다시 읽는다). 전체 표는 api-spec.md § 서버 에이전트 API
- **배포** (서버 한 대에서, 그 서버의 노드 작업으로): OS 판정 → 없으면 설치, 있으면 출처와 상관없이 그대로 쓴다(출처를 바꾸지 않는다) → 설정 파일의 정해진 키만 고친다(다른 줄과 주석은 그대로, 원자적으로 쓰고 이전 내용은 백업) → 바뀐 것이 있거나, 서비스가 `active`가 아니거나, 지금 붙어 있지 않으면 enable하고 다시 시작(설정을 쓰고 다시 시작하기 전에 패널이 죽으면 다음 실행에는 값이 이미 맞고 서비스도 돌지만 에이전트는 예전 서버를 보고 있다). 바뀐 것 없이 서비스가 시작·다시 읽는 중이면 다시 시작하지 않고 기다린다 → 최대 60초 동안 위 판정으로 붙기를 기다려(그때 서비스가 시작·다시 읽는 중이면 30초 더, Zabbix 서버가 이 호스트를 모른다고 답하는 중이면 에이전트의 다음 재시도를 기다려 모두 150초까지 — 배포판 7.0.22는 거절 뒤 60초가 지나야 다시 묻고 7.0.32는 2·4·8·16·32·60초로 늘려 가므로, 첫 요청에 등록하는 서버라도 회복 줄은 60초를 조금 넘겨 온다), 붙지 않으면 그 서버의 단계는 실패다. 실패 문장은 실제로 기다린 시간을 말한다. 설정 파일이 링크면 링크는 두고 그것이 가리키는 파일을 고친다 — 패널의 사용자(root)가 만든 링크만 따라가고, 다른 사용자가 만든 링크(`/var/ossec/etc`는 wazuh 그룹이 쓸 수 있다)면 쓰지 않고 실패한다. apt는 패키지 화면의 거래(`JobTransaction`)로 돌아 dpkg 잠금과 패널의 다른 설치와 겹치지 않는다
  - Zabbix: 벤더 저장소 `https://repo.zabbix.com/zabbix/7.0/{ubuntu,debian} <codename> main`, 키는 지문 `4C3D6F2CC75F5146754FC374D913219AB5333005`이 맞는 것만 keyring에 넣고, apt pin으로 벤더 7.0이 OS 패키지보다 앞선다(OS 패키지의 epoch와 상관없이). 벤더가 빌드하지 않는 릴리스(Ubuntu 25.x)는 OS 자체 저장소의 `zabbix-agent2`. 서버에 이미 있는 repo.zabbix.com 소스는 켜져 있고 `zabbix/7.0`을 가리킬 때만 그대로 쓰고, 다른 시리즈·tools만·꺼진(deb822 `Enabled: no`) 소스는 건드리지 않은 채 우리 7.0 소스를 더하며 실행 기록에 무엇을 보았는지 적는다(이미 깔린 에이전트는 그대로). `/etc/zabbix/zabbix_agent2.conf`의 `Server`·`ServerActive`·`HostMetadata`(값이 있을 때)만 고치고, `Hostname`은 값이 있으면 그대로, 비었으면(`HostnameItem`이 있으면 그것이 이름을 정하므로 그대로) 클러스터의 서버 이름, 벤더 기본값 `Zabbix server`면 `HostnameItem`이 있어도 서버 이름으로 바꾼다(정해진 Hostname이 HostnameItem보다 앞서, 두면 그런 서버가 모두 같은 호스트로 등록된다). 서버 이름이 Zabbix가 받는 이름(영문자·숫자·공백·`.`·`_`·`-`, 128자까지)이 아니면 비었을 때는 그대로 두고, `Zabbix server`일 때는 그 까닭과 함께 Zabbix 단계가 실패한다. 설정이 Include한 파일(디렉터리 안의 링크도 따라간다)이 같은 키를 정하면 고치지 않고 거기서 고치라며 실패한다. ufw가 켜진 서버(Proxmox VE 제외 — pve-firewall은 건드리지 않음)는 Zabbix 서버 주소에서 10050/tcp를 연다(주석 `sfpanel-zabbix-agent`)
  - Wazuh: 벤더 저장소 `https://packages.wazuh.com/4.x/apt/ stable main`, 키 지문 `0DCFCA5547B19D2A6099506096B3EE5F29111145`(이 키는 2027-05-15에 만료). `/var/ossec/etc/ossec.conf`의 `<client><server><address>`와 `<enrollment>`의 `manager_address`·`groups`만 고친다. `<server>`가 여럿이면 매니저 사이 페일오버는 운영자의 것이라 고치지 않고 실패한다
- **버전 고정·hold**: Wazuh는 저장소의 최신이 아니라 연결값의 버전(기본 `4.14.10`)을 `wazuh-agent=<버전>-1`로 정확히 깔고 `apt-mark hold`한다 — 매니저는 자기보다 새 에이전트를 거부하는데 저장소의 최신(4.14.11)이 매니저 4.14.10보다 새것이다. hold는 패키지 화면의 전체 업그레이드도 막는다. 이미 깔린 에이전트가 정한 버전보다 새것이면 건드리지 않고 건너뛰고(`newer`), 오래된 것은 올리지 않고 값만 맞춘 뒤 hold한다. apt가 실패하거나 멈춰 반쯤 깔린 채(`half-configured`·`unpacked` 등 dpkg가 `not-installed`·`config-files` 말고 어떤 상태로든 아는 것) 남은 에이전트도 hold한다. hold는 패키지 거래 밖에서 돌므로 그사이 다른 apt가 dpkg 잠금을 쥐고 있으면 10초 뒤 한 번 더 해 본다. Zabbix는 버전을 고정하지 않는다
- **다시 등록**: Wazuh 에이전트는 ossec.conf가 **다른** 매니저를 가리키고 있을 때만 다시 등록시킨다 — `client.keys`를 비우고(이전 키는 백업, ossec.conf보다 먼저 비워 중간에 멈춘 실행도 다음 실행이 바뀐 것을 다시 본다) 새 매니저에 등록하게 하며, 실행 기록에 `re-enroll: manager changed from <이전> to <새>`로 적는다. 주소가 비었거나 패키지의 자리표시자면 첫 등록이고, 같은 매니저면 다시 등록하지 않는다. 같은 매니저인지는 표기(대소문자, IP의 두 표기)로 먼저 보고, 다르면 두 이름을 그 서버에서 각각 2초 안에 찾아 겹치는 주소가 하나라도 있으면 같은 매니저로 본다 — 주소만 클러스터의 표기로 바꾸고 키는 그대로 둔다(같은 이름의 에이전트를 매니저가 다시 받아 주지 않아 키를 잃는다). 예전 매니저의 이름이 더는 없으면 다른 매니저이고, 이름 찾기가 다른 까닭으로 실패하거나 클러스터의 매니저 이름이 없으면 판단하지 않고 ossec.conf와 `client.keys`를 그대로 둔 채 실패한다(ossec.conf를 고치고 나면 매니저가 바뀐 것을 다음 실행이 다시 볼 수 없다). 다시 등록할 때 `<enrollment><enabled>`가 `yes`가 아니면 `yes`로 켜고 실행 기록에 적는다 — 키를 비운 에이전트는 등록이 켜져 있어야 새 키를 받는다. 그룹(`<enrollment><groups>`)과 Zabbix HostMetadata는 등록할 때만 효력이 있어, 이미 등록된 서버는 다시 적용해도 그대로다 — 연결값 카드와 서버 표 아래가 그렇게 말하고(표의 "주소가 중앙 값과 같음"은 주소만 비교한다), 배포와 다시 적용은 저장된 값으로 돌므로 카드에 저장하지 않은 변경이 있는 동안 꺼진다, Wazuh는 실행 기록에도 적는다. 이미 등록된 서버의 그룹 변경은 서버 쪽(API) 일이다
- **건드리지 않는 서버** (그 단계를 건너뜀으로 기록하고 다음 단계로, `SERVER_AGENT_SKIPPED`): Debian·Ubuntu 계열이 아닌 OS, 옛 Zabbix 에이전트(`zabbix-agent`, agentd)만 있는 서버(agent2를 옆에 깔면 10050 충돌·이중 등록), 패키지 밖에서 설치된 에이전트(`apt remove`로 지우고 설정만 남은 패키지는 여기 들지 않는다 — 없는 것으로 보고 다시 설치한다), 벤더 저장소에도 OS에도 `zabbix-agent2`가 없는 OS, 정한 버전보다 새 Wazuh. 미리 보기와 실행 화면의 단계 출력 창이 노드마다 그 이유를 운영자의 언어로 보인다(설치된 버전·정한 버전, OS 이름을 넣어서 — 실행 기록 단계의 `code`·`details`, 그것이 없는 이전 실행은 노드의 영어 문장)
- **혼합 버전**: 이 단계를 돌리는 노드는 하트비트에 `server-agent-step-v1`을 알린다. `agent` 단계가 있는 작업에서 그것을 알리지 않는 노드는 실행 전에 빠지고(`step_unsupported` — 업데이트 필요), 모든 매니저가 알려야 실행된다(`TASK_MANAGERS_NOT_READY`). `/agents/status`가 없는 옛 노드는 화면의 그 행에 "업데이트하세요"(404). 연결값이 저장되지 않은 에이전트의 작업은 미리 보기·시작이 `SERVER_AGENT_NOT_CONFIGURED`
- **관련 엔드포인트**: `GET /api/v1/agents/status`(매니저·에이전트), `GET`·`PUT /api/v1/agents/settings`(매니저 — 쓰기는 받은 매니저가 정규화·검사해 리더로 보내고 리더가 다시 검사해 저장, 거부는 `SERVER_AGENT_SETTINGS_INVALID`), api-spec.md § 서버 에이전트 API

---

## 인증 & 보안

| 항목 | 구현 |
|------|------|
| **인증 방식** | JWT 토큰 기반 (HS256, `Authorization: Bearer <token>` 헤더) |
| **토큰 생성** | `golang-jwt/jwt/v5` — username, 발급/만료 시간 클레임 포함 |
| **토큰 만료** | 설정 가능 (기본 24시간, `config.yaml`의 `token_expiry`) |
| **비밀번호 해싱** | bcrypt (golang.org/x/crypto, DefaultCost) |
| **2단계 인증** | TOTP (pquerna/otp) — Google Authenticator 등 호환, QR 코드 지원. **복구 코드**(SHA-256 해시 1회용, 클러스터는 Raft FSM 복제) 로그인 대체 경로 |
| **WebSocket 인증** | **단발성 ws-ticket**(`POST /auth/ws-ticket`, 60초 1회용) 우선 — JWT가 URL에 남지 않음. 레거시 `?token=<JWT>` 쿼리 폴백 |
| **세션 지속** | 리프레시 토큰 체인 (`refresh_tokens` 테이블, httpOnly 쿠키 + 회전식 `POST /auth/refresh`). **(v0.43.0)** 비밀번호 변경/2FA 토글 시 다른 세션의 체인 폐기 |
| **JWT 미들웨어** | Echo 미들웨어로 보호 라우트 그룹 인증 처리 |
| **초기 설정** | 셋업 위저드 — admin 계정 미존재 시 공개 엔드포인트로 최초 계정 생성. **(v0.54.0)** 첫 설정은 loopback/RFC1918 소스만 허용 (공용 호스트는 SSH 터널) |
| **비밀번호 정책** | 최소 **12자** + 공용 비밀번호 denylist 거부 (v0.54.0) |
| **헬스 체크** | `/api/v1/health`는 readiness 프로브 — SQLite ping(2초 바운드) 실패 시 503 (v0.52.0) |
| **파일 시스템 보호** | 절대 경로 필수, `..` 트래버설 차단, 시스템 핵심 경로 삭제 금지 |
| **패키지 이름 검증** | 정규식으로 안전한 문자만 허용 (`a-zA-Z0-9._+-`) |
| **로그 접근 제어** | 허용 목록(allowlist) 기반 — 사전 정의된 로그 소스 및 커스텀 소스만 읽기 가능 |
| **서비스 하드닝** | systemd: `ProtectSystem=full`, `NoNewPrivileges`, `LimitNOFILE=65536` |
| **설정 파일 보안** | 설치 시 `chmod 600` 적용 (config.yaml) |

---

## 설정

### 설정 파일

- **형식**: YAML
- **경로**: `config.yaml` (기본) 또는 명령줄 인수로 지정 (예: `/etc/sfpanel/config.yaml`)
- **동작**: 설정 파일이 없으면 기본값으로 실행

### 주요 설정 항목

| 섹션 | 키 | 기본값 | 설명 |
|------|-----|--------|------|
| `server.host` | host | `0.0.0.0` | 바인딩 호스트 주소 |
| `server.port` | port | `3628` | 서버 포트 |
| `server.stacks_path` | stacks_path | `/opt/stacks` | Docker Compose 스택 루트 (앱스토어 설치 위치, 부팅 시 스캔) |
| `database.path` | path | `./sfpanel.db` | SQLite 데이터베이스 파일 경로 |
| `auth.jwt_secret` | jwt_secret | (없음) | JWT 서명 시크릿 (반드시 변경 필요) |
| `auth.token_expiry` | token_expiry | `24h` | JWT 토큰 만료 시간 (Go duration 형식) |
| `docker.socket` | socket | `unix:///var/run/docker.sock` | Docker 소켓 경로 |
| `log.level` | level | `info` | 로그 레벨 (debug, info, warn, error) |
| `log.file` | file | (없음) | 로그 파일 경로 |
| `cluster.enabled` | enabled | `false` | 클러스터 모드 활성화 |
| `cluster.name` | name | (없음) | 클러스터 이름 |
| `cluster.node_id` | node_id | (없음) | 노드 UUID (자동 생성) |
| `cluster.node_name` | node_name | (없음) | 노드 표시 이름 |
| `cluster.grpc_port` | grpc_port | `3629` | gRPC 통신 포트 (Raft 전송은 `grpc_port + 1` — 기본 3630에 별도 바인딩) |
| `cluster.data_dir` | data_dir | `/var/lib/sfpanel/cluster` | Raft 데이터 저장 경로 |
| `cluster.cert_dir` | cert_dir | `/etc/sfpanel/cluster` | mTLS 인증서 저장 경로 |
| `cluster.advertise_address` | advertise_address | (없음) | 다른 노드가 접근할 IP |
| `cluster.raft_tls` | raft_tls | `false` | Raft 전송 계층 TLS 암호화 (초기화 시 설정) |

### 런타임 설정 (SQLite 저장)

| 키 | 기본값 | 설명 |
|-----|--------|------|
| `terminal_timeout` | `30` | 터미널 유휴 세션 타임아웃 (분, 0=무제한) |
| `max_upload_size` | `1024` | 파일 업로드 최대 크기 (MB) |

---

## 데이터베이스 스키마

SQLite (WAL 모드, busy_timeout 5000ms, `SetMaxOpenConns(4)`, 추가 프래그마: `synchronous(NORMAL)`, `mmap_size=256MB`, `cache_size=8MB`, `foreign_keys(on)`) — `schema_migrations` 테이블로 추적되는 **35단계** 버전 마이그레이션, 테이블 **16개**. 상세 스키마는 `docs/specs/db-schema.md` 참조.

| 테이블 | 용도 |
|--------|------|
| `admin` | 관리자 계정 (username, password hash, TOTP secret 평문 저장, `recovery_codes` — m35) |
| `sessions` | 세션 토큰 해시 (현재 미사용, 향후 블랙리스트용 예약) |
| `compose_projects` | Docker Compose 프로젝트 메타 (name, yaml_path, status) |
| `settings` | 키-값 설정 (terminal_timeout, max_upload_size, appstore_cache, `appstore_installed_*` 동적 키) |
| `custom_log_sources` | 커스텀 로그 소스 (source_id, name, path) |
| `metrics_history` | CPU/메모리 시계열 (60초 간격, 24시간 롤링, ms 단위 time PK) |
| `audit_logs` | API 감사 로그 (method/path/status/ip/node_id, 최대 50,000행, 5분 주기 정리) |
| `alert_channels` | 알림 채널 (discord/telegram/webhook, config JSON) |
| `alert_rules` | 알림 규칙 (type/condition JSON/channel_ids/severity/cooldown/node_scope) |
| `alert_history` | 알림 이력 (자동 정리 없음, 수동 삭제만) |
| `refresh_tokens` | 회전식 리프레시 토큰 체인 (m14) |
| `container_metrics_history` | 컨테이너 CPU/메모리 관측성 히스토리 (m16) |
| `container_events` | 컨테이너 수명주기 이벤트 타임라인 (m17) |
| `docker_volume_usage` | 볼륨 사용량 캐시 (m20) |
| `image_signatures` | **dead schema** — v0.13.0에서 제거된 Cosign 이미지 검증 기능의 잔재 (m21, 미사용·재사용 금지) |
| `backup_schedule` | 예약 백업 설정/마지막 실행 상태 (m33–34) |

---

## API 엔드포인트

> **주의**: 아래 표는 v0.9.0 시점 스냅샷에 고가시 누락분만 덧댄 것으로, 이후 추가된 라우트를 다수 누락한다. 전체 카탈로그의 권위 문서는 `docs/specs/api-spec.md`(REST/SSE) · `docs/specs/websocket-spec.md`(WS)이다.

### 공개 (인증 불필요)

| 메서드 | 경로 | 설명 |
|--------|------|------|
| GET | `/api/v1/health` | 헬스 체크 — **(v0.52.0)** DB-ping readiness, 실패 시 503 |
| POST | `/api/v1/auth/refresh` | 리프레시 토큰 회전 (httpOnly 쿠키 기반) |
| POST | `/api/v1/auth/login` | 로그인 (JWT 토큰 발급) |
| GET | `/api/v1/auth/setup-status` | 초기 설정 필요 여부 확인 |
| POST | `/api/v1/auth/setup` | 최초 관리자 계정 생성 |

### 인증 필요 (Bearer JWT)

| 메서드 | 경로 | 설명 |
|--------|------|------|
| POST | `/api/v1/auth/2fa/setup` | 2FA 시크릿 생성 |
| POST | `/api/v1/auth/2fa/verify` | 2FA 코드 검증 및 활성화 |
| DELETE | `/api/v1/auth/2fa` | 2FA 비활성화 (비밀번호 + 현재 TOTP 재확인) |
| GET | `/api/v1/auth/2fa/recovery/status` | 2FA 복구 코드 생성 여부/잔여 개수 |
| POST | `/api/v1/auth/2fa/recovery` | 2FA 복구 코드 생성/재생성 |
| POST | `/api/v1/auth/ws-ticket` | 단발성 WS 인증 티켓 발급 (60초 1회용) |
| GET | `/api/v1/auth/sessions` | 이 매니저에 로그인한 기기 목록 |
| DELETE | `/api/v1/auth/sessions/:id` | 한 기기 로그아웃 (`/auth/sessions`는 다른 기기 모두) |
| POST | `/api/v1/auth/change-password` | 비밀번호 변경 |
| GET | `/api/v1/settings` | 설정 조회 |
| PUT | `/api/v1/settings` | 설정 업데이트 |
| GET | `/api/v1/system/info` | 시스템 정보 + 현재 메트릭 + 버전 |
| GET | `/api/v1/system/metrics-history` | 24시간 메트릭 히스토리 |
| GET | `/api/v1/system/processes` | Top 10 프로세스 |
| GET | `/api/v1/system/processes/list` | 전체 프로세스 목록 (검색/정렬) |
| POST | `/api/v1/system/processes/:pid/kill` | 프로세스 시그널 전송 |
| GET | `/api/v1/system/services` | Systemd 서비스 목록 |
| GET | `/api/v1/system/services/:name/logs` | 서비스 로그 조회 |
| POST | `/api/v1/system/services/:name/start` | 서비스 시작 |
| POST | `/api/v1/system/services/:name/stop` | 서비스 중지 |
| POST | `/api/v1/system/services/:name/restart` | 서비스 재시작 |
| POST | `/api/v1/system/services/:name/enable` | 서비스 활성화 |
| POST | `/api/v1/system/services/:name/disable` | 서비스 비활성화 |
| GET | `/api/v1/files` | 디렉토리 목록 |
| GET | `/api/v1/files/read` | 파일 읽기 |
| POST | `/api/v1/files/write` | 파일 쓰기 |
| POST | `/api/v1/files/mkdir` | 디렉토리 생성 |
| DELETE | `/api/v1/files` | 파일/디렉토리 삭제 |
| POST | `/api/v1/files/rename` | 이름 변경/이동 |
| GET | `/api/v1/files/download` | 파일 다운로드 |
| POST | `/api/v1/files/upload` | 파일 업로드 (multipart) |
| GET | `/api/v1/cron` | Cron 작업 목록 |
| POST | `/api/v1/cron` | Cron 작업 생성 |
| PUT | `/api/v1/cron/:id` | Cron 작업 수정 |
| DELETE | `/api/v1/cron/:id` | Cron 작업 삭제 |
| GET | `/api/v1/logs/sources` | 로그 소스 목록 |
| GET | `/api/v1/logs/read` | 로그 읽기 (tail) |
| POST | `/api/v1/logs/custom-sources` | 커스텀 로그 소스 추가 |
| DELETE | `/api/v1/logs/custom-sources/:id` | 커스텀 로그 소스 삭제 |
| GET | `/api/v1/network/interfaces` | 네트워크 인터페이스 목록 |
| GET | `/api/v1/network/interfaces/:name` | 네트워크 인터페이스 상세 |
| PUT | `/api/v1/network/interfaces/:name` | 네트워크 인터페이스 설정 변경 |
| POST | `/api/v1/network/apply` | Netplan 설정 적용 |
| GET | `/api/v1/network/dns` | DNS 설정 조회 |
| GET | `/api/v1/network/routes` | 라우팅 테이블 조회 |
| GET | `/api/v1/network/bonds` | 본드 목록 |
| POST | `/api/v1/network/bonds` | 본드 생성 |
| DELETE | `/api/v1/network/bonds/:name` | 본드 삭제 |
| GET | `/api/v1/disks/overview` | 디스크 목록 및 개요 |
| GET | `/api/v1/disks/iostat` | 디스크 I/O 통계 |
| POST | `/api/v1/disks/usage` | 디스크 사용량 분석 |
| GET | `/api/v1/disks/smartmontools-status` | smartmontools 설치 상태 |
| POST | `/api/v1/disks/install-smartmontools` | smartmontools 설치 |
| GET | `/api/v1/disks/:device/smart` | 디스크 SMART 정보 |
| GET | `/api/v1/disks/:device/partitions` | 파티션 목록 |
| POST | `/api/v1/disks/:device/partitions` | 파티션 생성 |
| DELETE | `/api/v1/disks/:device/partitions/:number` | 파티션 삭제 |
| GET | `/api/v1/filesystems` | 파일시스템 목록 |
| POST | `/api/v1/filesystems/format` | 파티션 포맷 |
| POST | `/api/v1/filesystems/mount` | 파일시스템 마운트 |
| POST | `/api/v1/filesystems/unmount` | 파일시스템 언마운트 |
| POST | `/api/v1/filesystems/resize` | 파일시스템 리사이즈 |
| GET | `/api/v1/filesystems/expand-check` | 파일시스템 확장 가능 여부 확인 |
| POST | `/api/v1/filesystems/expand` | 파일시스템 확장 |
| GET | `/api/v1/lvm/pvs` | LVM PV 목록 |
| GET | `/api/v1/lvm/vgs` | LVM VG 목록 |
| GET | `/api/v1/lvm/lvs` | LVM LV 목록 |
| POST | `/api/v1/lvm/pvs` | PV 생성 |
| POST | `/api/v1/lvm/vgs` | VG 생성 |
| POST | `/api/v1/lvm/lvs` | LV 생성 |
| DELETE | `/api/v1/lvm/pvs/:name` | PV 삭제 |
| DELETE | `/api/v1/lvm/vgs/:name` | VG 삭제 |
| DELETE | `/api/v1/lvm/lvs/:vg/:name` | LV 삭제 |
| POST | `/api/v1/lvm/lvs/resize` | LV 리사이즈 |
| GET | `/api/v1/raid` | RAID 배열 목록 |
| GET | `/api/v1/raid/:name` | RAID 배열 상세 |
| POST | `/api/v1/raid` | RAID 생성 |
| DELETE | `/api/v1/raid/:name` | RAID 삭제 |
| POST | `/api/v1/raid/:name/add` | RAID 디스크 추가 |
| POST | `/api/v1/raid/:name/remove` | RAID 디스크 제거 |
| GET | `/api/v1/swap` | 스왑 정보 |
| POST | `/api/v1/swap` | 스왑 생성 |
| DELETE | `/api/v1/swap` | 스왑 삭제 |
| PUT | `/api/v1/swap/swappiness` | swappiness 설정 |
| GET | `/api/v1/swap/resize-check` | 스왑 리사이즈 안전성 확인 |
| GET | `/api/v1/swap/resize-check` | 스왑 리사이즈 안전성 확인 |
| PUT | `/api/v1/swap/resize` | 스왑 리사이즈 |
| GET | `/api/v1/packages/updates` | 업데이트 가능 패키지 조회 |
| POST | `/api/v1/packages/upgrade` | 패키지 업그레이드 |
| POST | `/api/v1/packages/install` | 패키지 설치 |
| POST | `/api/v1/packages/remove` | 패키지 제거 |
| GET | `/api/v1/packages/search` | 패키지 검색 |
| GET | `/api/v1/packages/docker-status` | Docker 설치 상태 확인 |
| POST | `/api/v1/packages/install-docker` | Docker 설치 (SSE 스트리밍) |
| GET | `/api/v1/appstore/categories` | 앱스토어 카테고리 목록 |
| GET | `/api/v1/appstore/apps` | 앱 목록 (카테고리 필터) |
| GET | `/api/v1/appstore/apps/:id` | 앱 상세 정보 + Compose YAML |
| POST | `/api/v1/appstore/apps/:id/install` | 앱 설치 |
| DELETE | `/api/v1/appstore/apps/:id` | (v0.42.0) 앱 언인스톨 |
| GET | `/api/v1/appstore/installed` | 설치된 앱 목록 |
| POST | `/api/v1/appstore/refresh` | 앱스토어 캐시 갱신 |
| GET | `/api/v1/firewall/status` | UFW 상태 조회 |
| POST | `/api/v1/firewall/enable` | UFW 활성화 |
| POST | `/api/v1/firewall/disable` | UFW 비활성화 |
| GET | `/api/v1/firewall/rules` | UFW 규칙 목록 |
| POST | `/api/v1/firewall/rules` | UFW 규칙 추가 |
| DELETE | `/api/v1/firewall/rules/:number` | UFW 규칙 삭제 |
| GET | `/api/v1/firewall/ports` | 리스닝 포트 목록 (ss) |
| GET | `/api/v1/firewall/docker` | Docker 방화벽 규칙 목록 |
| POST | `/api/v1/firewall/docker/rules` | Docker 방화벽 규칙 추가 |
| DELETE | `/api/v1/firewall/docker/rules/:number` | Docker 방화벽 규칙 삭제 |
| GET | `/api/v1/fail2ban/status` | Fail2ban 설치/실행 상태 |
| POST | `/api/v1/fail2ban/install` | Fail2ban 설치 |
| GET | `/api/v1/fail2ban/templates` | Fail2ban jail 템플릿 목록 |
| GET | `/api/v1/fail2ban/jails` | Fail2ban jail 목록 |
| POST | `/api/v1/fail2ban/jails` | Fail2ban jail 생성 |
| DELETE | `/api/v1/fail2ban/jails/:name` | Fail2ban jail 삭제 |
| GET | `/api/v1/fail2ban/jails/:name` | Fail2ban jail 상세 |
| POST | `/api/v1/fail2ban/jails/:name/enable` | Fail2ban jail 활성화 |
| POST | `/api/v1/fail2ban/jails/:name/disable` | Fail2ban jail 비활성화 |
| PUT | `/api/v1/fail2ban/jails/:name/config` | Fail2ban jail 설정 변경 |
| POST | `/api/v1/fail2ban/jails/:name/unban` | Fail2ban IP 차단 해제 |

### Docker 전용 (Docker 소켓이 없으면 `503 DOCKER_UNAVAILABLE`)

| 메서드 | 경로 | 설명 |
|--------|------|------|
| GET | `/api/v1/docker/containers` | 컨테이너 목록 |
| POST | `/api/v1/docker/containers` | 컨테이너 생성 |
| GET | `/api/v1/docker/containers/:id/inspect` | 컨테이너 상세 정보 |
| GET | `/api/v1/docker/containers/:id/stats` | 컨테이너 CPU/메모리 통계 |
| POST | `/api/v1/docker/containers/:id/start` | 컨테이너 시작 |
| POST | `/api/v1/docker/containers/:id/stop` | 컨테이너 중지 |
| POST | `/api/v1/docker/containers/:id/restart` | 컨테이너 재시작 |
| DELETE | `/api/v1/docker/containers/:id` | 컨테이너 삭제 |
| GET | `/api/v1/docker/images` | 이미지 목록 |
| GET | `/api/v1/docker/images/search` | Docker Hub 이미지 검색 |
| GET | `/api/v1/docker/images/updates` | 실행 중 컨테이너 이미지의 레지스트리 업데이트 확인 |
| POST | `/api/v1/docker/images/pull` | 이미지 풀 |
| DELETE | `/api/v1/docker/images/:id` | 이미지 삭제 |
| GET | `/api/v1/docker/volumes` | 볼륨 목록 |
| POST | `/api/v1/docker/volumes` | 볼륨 생성 |
| DELETE | `/api/v1/docker/volumes/:name` | 볼륨 삭제 |
| GET | `/api/v1/docker/networks` | 네트워크 목록 |
| POST | `/api/v1/docker/networks` | 네트워크 생성 |
| DELETE | `/api/v1/docker/networks/:id` | 네트워크 삭제 |
| POST | `/api/v1/docker/prune/containers` | 중지된 컨테이너 정리 |
| POST | `/api/v1/docker/prune/images` | 미사용 이미지 정리 |
| POST | `/api/v1/docker/prune/volumes` | 미사용 볼륨 정리 |
| POST | `/api/v1/docker/prune/networks` | 컨테이너가 하나도 없는 네트워크 정리(멈춘 스택의 것은 둔다) |
| POST | `/api/v1/docker/prune/all` | 전체 리소스 일괄 정리 |
| GET | `/api/v1/docker/compose` | Compose 프로젝트 목록 (상태 포함) |
| POST | `/api/v1/docker/compose` | Compose 프로젝트 생성 |
| GET | `/api/v1/docker/compose/:project` | Compose 프로젝트 조회 (YAML 포함) |
| PUT | `/api/v1/docker/compose/:project` | Compose YAML 업데이트 |
| DELETE | `/api/v1/docker/compose/:project` | Compose 프로젝트 삭제 |
| POST | `/api/v1/docker/compose/:project/up` | Compose Up (detached) |
| POST | `/api/v1/docker/compose/:project/down` | Compose Down |
| GET | `/api/v1/docker/compose/:project/env` | Compose 환경변수(.env) 조회 |
| PUT | `/api/v1/docker/compose/:project/env` | Compose 환경변수(.env) 업데이트 |
| GET | `/api/v1/docker/compose/:project/services` | Compose 서비스 목록 |
| POST | `/api/v1/docker/compose/:project/services/:service/restart` | Compose 서비스 재시작 |
| POST | `/api/v1/docker/compose/:project/services/:service/stop` | Compose 서비스 중지 |
| POST | `/api/v1/docker/compose/:project/services/:service/start` | Compose 서비스 시작 |
| GET | `/api/v1/docker/compose/:project/services/:service/logs` | Compose 서비스 로그 |
| PUT | `/api/v1/docker/compose/:project/healthcheck/:service` | 서비스 healthcheck 적용 |
| DELETE | `/api/v1/docker/compose/:project/healthcheck/:service` | 서비스 healthcheck 제거 |
| POST | `/api/v1/docker/compose/:project/healthcheck/:service/test` | healthcheck 명령 시험 실행 |
| POST | `/api/v1/docker/compose/:project/check-updates` | 스택 업데이트 확인 (서비스별 diff) |
| POST | `/api/v1/docker/compose/:project/update` | 스택 풀+재생성 적용 |
| GET | `/api/v1/docker/compose/cluster-stacks` | (v0.47.0) 클러스터 전 노드 스택 집계 |
| POST | `/api/v1/docker/compose/:project/migrate/preflight` | 노드 간 마이그레이션 사전 점검 |
| POST | `/api/v1/docker/compose/:project/migrate` | 노드 간 마이그레이션 (SSE) |
| GET | `/api/v1/docker/compose/migrate/target-info` | 대상 노드 사실 조회 (내부 전용) |
| POST | `/api/v1/docker/compose/migrate-import` | 마이그레이션 번들 수신 (내부 전용) |
| GET | `/api/v1/docker/compose/:project/migrate-source/info` | 원본 세션 — 원본 쪽 사전 점검 사실 (내부 전용) |
| POST | `/api/v1/docker/compose/:project/migrate-source` | 원본 세션 — 정지·포장 후 매니저의 결과를 기다림 (SSE, 내부 전용) |
| GET | `/api/v1/docker/compose/:project/migrate-source/bundle` | 원본 세션의 번들 (내부 전용) |
| POST | `/api/v1/docker/compose/:project/migrate-source/outcome` | 원본 세션에 결과 알림 (내부 전용) |

### WebSocket 엔드포인트 (단발성 ws-ticket 우선 인증, 레거시 `?token=` 폴백)

총 8개. `/ws/cluster/overview`를 제외한 7개는 `?node=X`로 클러스터 원격 릴레이 가능 (`internal/cluster/ws_relay.go`).

| 경로 | 설명 |
|------|------|
| `/ws/metrics` | 실시간 시스템 메트릭 (약 3초 주기 JSON) |
| `/ws/logs` | 실시간 로그 스트리밍 (`tail -f`, 쿼리 `source=syslog/auth/kern/sfpanel/dpkg/firewall/fail2ban/custom_*`) |
| `/ws/terminal` | 서버 PTY 세션 (영속, 256KB 스크롤백, 최대 20 세션, idle 타임아웃 DB `terminal_timeout`; **(v0.53.0)** 오픈 시 감사 기록) |
| `/ws/docker/containers/:id/logs` | 컨테이너 로그 (`tail`/`timestamps`/`stream`/`since` 쿼리) |
| `/ws/docker/containers/:id/exec` | 컨테이너 셸 exec (TextMessage 양방향 + resize JSON; **(v0.53.0)** 오픈 시 감사 기록) |
| `/ws/docker/compose/:project/logs` | Compose 프로젝트 로그 (`service` 필터 가능) |
| `/ws/ai/attach` | (v0.73.0) AI 세션 접속 — 패널이 관리하는 tmux 세션에 붙는 PTY (`session_id` 쿼리) |
| `/ws/cluster/overview` | (v0.31.0) 클러스터 status+overview+이벤트 통합 스냅샷 푸시 — 클러스터 로컬, 노드 릴레이 미적용 |

### SSE 스트리밍 엔드포인트 (`Content-Type: text/event-stream`)

대표 목록 (전체 카탈로그는 `docs/specs/websocket-spec.md`). JWT 미들웨어 적용. 장시간 실행 작업의 실시간 진행률 스트리밍용. 클러스터 프록시 시 HTTP 직접 릴레이(5분 타임아웃).

| 경로 | 용도 | 이벤트 형식 |
|------|------|-----------|
| `POST /api/v1/system/update` | SFPanel 자체 업데이트 | JSON `{step, message}` (downloading/verifying/extracting/replacing/restarting/complete) |
| `POST /api/v1/docker/images/pull` | Docker 이미지 풀 | JSON (Docker API 이벤트 그대로) |
| `POST /api/v1/docker/compose/:project/up-stream` | Compose 프로젝트 시작 | JSON `{phase, line}` |
| `POST /api/v1/docker/compose/:project/update-stream` | Compose 스택 풀+재생성 | JSON `{phase, line}` |
| `POST /api/v1/docker/compose/:project/migrate` | 노드 간 스택 마이그레이션 (에이전트의 스택은 매니저가 중개) | JSON `{phase, message, done}` (preflight/quiesce/package/transfer/finalize/done) |
| `POST /api/v1/appstore/apps/:id/install` | 앱스토어 앱 설치 | JSON `{stage, message, done, success}` |
| `POST /api/v1/packages/install-docker` | Docker 엔진 설치 (get.docker.com) | 평문 라인 + `[DONE]` |
| `POST /api/v1/packages/install-node` | Node.js/NVM 설치 | 평문 라인 + `[DONE]` |
| `POST /api/v1/packages/node-install-version` | Node.js 특정 버전 설치 | 평문 라인 + `[DONE]` |
| `POST /api/v1/packages/upgrade` | 패키지 업그레이드 (전체/선택) | 평문 라인 + `[DONE]` |
| `POST /api/v1/ai/tools/:tool/install-stream` · `update-stream` | AI CLI 설치/업데이트 (계정별) | 평문 라인 + `[DONE]` |
| `POST /api/v1/network/tailscale/install` | Tailscale 설치 | 평문 라인 + `[DONE]` |
| `POST /api/v1/cluster/update` | 멀티노드 업데이트 오케스트레이션 | JSON — `{overall, …}` 실행 상태, `{wave, waves, nodes}` 물결, `{node_id, node_name, step, message}` 노드 |
| `GET /api/v1/cluster/task-runs/:id/stream` | 그룹 작업 실행의 진행 (어느 매니저든 답함) | JSON `{type}` — `snapshot` / `node` / `run` / `end`, 15초 `: keepalive` |

### API 응답 형식

모든 REST API 응답은 통일된 JSON 형식:

```json
// 성공
{"success": true, "data": {...}}

// 실패 — details(선택)는 번역 문장이 부르는 대상(유닛·VMID·장치·저장소)
{"success": false, "error": {"code": "ERROR_CODE", "message": "사람이 읽을 수 있는 메시지", "details": {"unit": "corosync.service"}}}
```

작업은 했지만 함께 알릴 문제가 있으면 `data.warnings`(`[{code, message, details}]`)에 싣는다(api-spec.md § 응답 형식).

---

## 프론트엔드 페이지

모든 페이지 컴포넌트는 `React.lazy()`로 지연 로딩되며, `<Suspense>` 폴백으로 스피너를 표시합니다. 제목과 탭 줄은 페이지가 아니라 `web/src/components/Section.tsx`가 메뉴 레지스트리에서 읽어 그립니다.

| 페이지 | 파일 | 설명 |
|--------|------|------|
| Connect | `web/src/pages/Connect.tsx` | (Tauri 전용) 원격 서버 접속 (URL 입력 + health check + 진단) |
| Login | `web/src/pages/Login.tsx` | 로그인 (username + password + TOTP/복구 코드) |
| Setup | `web/src/pages/Setup.tsx` | 최초 관리자 계정 생성 위저드 |
| Dashboard | `web/src/pages/Dashboard.tsx` | 시스템 대시보드 |
| AppStore | `web/src/pages/AppStore.tsx` | 앱스토어 (원클릭 Docker 앱 설치, `/appstore/:appId` 딥링크) |
| Cluster | `web/src/pages/Cluster.tsx` | 클러스터 라우트의 틀 — 단일 서버를 만들기·가입 화면으로 보내고 Outlet을 넘긴다 |
| ClusterOverview / ClusterNodes | `web/src/pages/cluster/` | 클러스터 개요 / 노드 관리(에이전트 추가 대화상자가 참가 토큰을 맡음) |
| Agents | `web/src/pages/Agents.tsx` + `pages/agents/**` | 모니터링 에이전트 — 클러스터의 Zabbix·Wazuh 연결값과 서버마다의 실제 연결, 배포는 그룹 작업으로(§30). 클러스터에서만 있고 `?node=`가 없다 |
| Map | `web/src/pages/Map.tsx` + `pages/map/MapDevices·MapRack.tsx` | 구성도 — 탭: 기기(`/map`, nmap 스캔 결과·지켜보기), 랙(`/map/rack`). 클러스터에서는 모든 서버의 것이라 `?node=`가 없다 |
| Docker | `web/src/pages/Docker.tsx` | Docker 화면들의 틀 — ⋯의 전체 정리, Docker 설치 카드, 출력 창 (탭: 스택, 컨테이너, 리소스 ▾ 이미지·볼륨·네트워크, 앱스토어) |
| DockerStacks | `web/src/pages/docker/DockerStacks.tsx` | Docker Compose 스택 관리 |
| DockerContainers | `web/src/pages/docker/DockerContainers.tsx` | 컨테이너 관리 (독립형 컨테이너 생성은 페이지 내 CreateContainerDialog — 별도 페이지 아님) |
| DockerImages | `web/src/pages/docker/DockerImages.tsx` | 이미지 관리 |
| DockerVolumes | `web/src/pages/docker/DockerVolumes.tsx` | 볼륨 관리 |
| DockerNetworks | `web/src/pages/docker/DockerNetworks.tsx` | 네트워크 관리 |
| Terminal | `web/src/pages/Terminal.tsx` | 터미널 — tmux 세션(셸·Claude·Codex·Gemini) 레일 + 큰 패널, tmux가 없으면 PTY 폴백 (v0.76.0에 AI 코딩 페이지 통합, `/ai`는 리다이렉트) |
| Files | `web/src/pages/Files.tsx` | 파일 관리자 |
| Logs | `web/src/pages/Logs.tsx` | 로그 뷰어 |
| CronJobs | `web/src/pages/CronJobs.tsx` | Cron 작업 관리 |
| Processes | `web/src/pages/Processes.tsx` | 프로세스 관리 |
| 네트워크 / VPN | `web/src/pages/network/` | 인터페이스, WireGuard, Tailscale — 탭마다 화면 하나 |
| 디스크 | `web/src/pages/disk/` | 디스크 관리 — 탭마다 화면 하나 (Overview, Usage, Filesystems, Swap, NetworkShares, Partitions, LVM, RAID) |
| DiskUsage | `web/src/pages/disk/DiskUsage.tsx` | 경로/깊이별 디스크 사용량 탐색기 |
| Services | `web/src/pages/Services.tsx` | Systemd 서비스 관리 |
| 방화벽 | `web/src/pages/firewall/` | 방화벽 관리 — 탭마다 화면 하나 (Rules, Ports, Fail2ban, Docker) |
| Packages | `web/src/pages/Packages.tsx` | 패키지 관리 + Docker 설치 |
| Tuning | `web/src/pages/Tuning.tsx` | 성능 튜닝 — 시스템의 다섯째 탭(`/tuning`), sysctl 조회·권장값 적용(§16) |
| Settings | `web/src/pages/Settings.tsx` | 설정 — 5탭 (계정 · 알림 · 업데이트·백업 · HTTPS 인증서 · 감사 로그, `?tab=`; 옛 `?scope=node` 주소는 replace) |
| 설정 서브패널 | `web/src/pages/settings/{Security,TwoFactorSetup,General,AlertSettings,Maintenance,UpdateCard,BackupCard,TLSCertificate,Audit}.tsx` | 코드 분할된 탭 패널 |

### 다국어 지원

- **지원 언어**: 영어 (`en.json`), 한국어 (`ko.json`)
- **감지 방식**: 브라우저 언어 자동 감지 (`i18next-browser-languagedetector`)
- **전환**: Settings 페이지에서 수동 전환 가능

---

## 빌드 & 배포

### 빌드 프로세스

```bash
# 전체 빌드 (Makefile)
make build
# 1. cd web && npm install && npm run build  → web/dist/ 생성 (~9.6MB, v0.49.0 Monaco 슬림화 후)
# 2. go build -ldflags="-s -w" -trimpath -o sfpanel ./cmd/sfpanel  → 바이너리 생성 (~33MB, web/dist 임베드 포함)

# 개발 모드
make dev-api   # Go 백엔드 (:3628)
make dev-web   # Vite 프론트엔드 (:5173, API 프록시 → :3628)

# 린트
make lint      # golangci-lint + eslint
```

### CI/CD 파이프라인

- **트리거**: `v*` 태그 푸시 (예: `v0.3.0`)
- **워크플로우**: `.github/workflows/release.yml`
  1. Checkout (full history)
  2. Go 설정 (go.mod에서 버전 자동 감지)
  3. Node.js 설정 (`.nvmrc` 기준 — 현재 22, `node-version-file` + npm 캐시)
  4. GoReleaser v2 실행 (`release --clean`)

### GoReleaser 설정

- **Before Hook**: `cd web && npm ci && npm run build` (프론트엔드 빌드)
- **빌드 타깃**: linux/amd64, linux/arm64 (CGO_ENABLED=0)
- **ldflags**: `-s -w` (디버그 심볼 제거) + version/commit/date 주입
- **아카이브**: `sfpanel_{version}_{os}_{arch}.tar.gz` (config.example.yaml 포함; **(v0.54.0)** `LICENSE` + `THIRD-PARTY-LICENSES.md` 동봉)
- **체크섬**: `checksums.txt` — **cosign keyless(Sigstore) 서명** `.sig`/`.pem` 첨부. **(v0.55.0)** cosign은 v2로 핀 — v3는 legacy `.sig`/`.pem` 출력 플래그를 제거해 배포된 패널의 업데이트 검증과 비호환. **(v0.56.0)** 표준 Sigstore 번들 `checksums.txt.sigstore.json`(cosign v3)을 **병행 발행** — v0.56+ 검증기는 번들 우선(불량 번들은 폴백 없이 하드 거부), 번들 자산 부재 시에만 legacy 쌍으로 폴백. legacy 발행은 구버전 패널의 셀프업데이트를 위해 무기한 유지
- **변경 로그**: 자동 생성 (docs/test/ci/chore 제외)
- **릴리즈**: GitHub Releases (드래프트 아님, 프리릴리즈 자동 감지)

### 설치 스크립트

```bash
# 설치
curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/main/scripts/install.sh | sudo bash

# 삭제 (config/DB/로그는 보존; --purge로 완전 제거)
curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/main/scripts/install.sh | sudo bash -s -- uninstall
```

**설치 과정**:
1. Root 권한, Linux OS, 아키텍처(amd64/arm64) 확인
2. GitHub API에서 최신 버전 조회 (`SFPANEL_VERSION=<ver>`로 특정 버전 핀 — 롤백/재현 설치)
3. 바이너리 다운로드 및 설치 (`/usr/local/bin/sfpanel`) — cosign 가용 시 서명 검증, `SFPANEL_REQUIRE_COSIGN=1`이면 서명 검증 실패/불가 시 설치 거부
4. 디렉토리 생성 (`/etc/sfpanel`, `/var/lib/sfpanel`, `/var/log/sfpanel`)
5. JWT 시크릿 자동 생성 포함 `config.yaml` 생성 (chmod 600)
6. systemd 서비스 등록, 활성화, 시작 — 유닛은 `RestrictSUIDSGID`를 쓰지 않는다. 패널이 실행하는 apt·dpkg가 setuid/setgid 비트를 설정하지 못하면(sudo, nfs-common, postfix 등) 설치·업그레이드가 실패하기 때문이다
7. 기존 설치 감지 시 서비스 중지 후 업그레이드 — **(v0.52.0)** 업그레이드 실패 시 이전 바이너리 복원 + 재시작(롤백). 클러스터 멤버 uninstall은 cluster leave 선행

**Proxmox VE 호스트**(`pve-manager` 설치로 판별): 설치 요약에서 ufw를 권하지 않는다(pve-firewall 옆의 ufw는 8006 웹 UI·클러스터·게스트 콘솔을 끊는다). `pve-firewall status`가 `Status: enabled`이면 루프백 확인은 통과해도 다른 기기는 막히므로, `/etc/pve/firewall/cluster.fw`의 `[RULES]`(또는 데이터센터 → 방화벽 → 추가)에 넣을 규칙을 출력한다: `IN ACCEPT -source <trusted-cidr> -p tcp -dport 3628`, SFPanel 노드 사이에는 `IN ACCEPT -source <sfpanel-node-ips> -p tcp -dport 3628:3630`. 출력하는 명령은 sudo가 있는 호스트에서만 `sudo`를 붙인다. 이 분기는 `cmd/sfpanel/install_script_test.go`가 PATH 스텁(가짜 `dpkg-query`·`pve-firewall`·`sudo`)으로 검증한다.

### 프로덕션 디렉토리 구조

```
/usr/local/bin/sfpanel           # 바이너리
/etc/sfpanel/config.yaml         # 설정 파일 (600 권한)
/etc/sfpanel/cluster/            # mTLS CA + 노드 인증서 (클러스터 모드)
/var/lib/sfpanel/sfpanel.db      # SQLite 데이터베이스
/var/lib/sfpanel/cluster/        # Raft 로그/스냅샷 (BoltDB, 클러스터 모드)
/var/lib/sfpanel/backups/        # 예약 백업 아카이브
/opt/stacks/<appID>/             # Compose 스택 (stacks_path 기본값; 앱스토어 설치 위치)
/var/log/sfpanel/sfpanel.log     # 로그 파일
/etc/systemd/system/sfpanel.service  # systemd 서비스 (Restart=always)
```

---

## 아키텍처 특징

- **Docker 비의존**: Docker가 없어도 패널 자체는 정상 동작 — Docker 소켓이 없는 동안 `/docker/*`·compose·`/ws/docker/*` 라우트는 `503 DOCKER_UNAVAILABLE`로 답하고, 소켓이 생기면 재시작 없이 연결 (v0.78.9+)
- **자동 마이그레이션**: 부팅 시 `schema_migrations` 추적 35단계 마이그레이션 적용 (멱등)
- **health = readiness 프로브** (v0.52.0): `/api/v1/health`가 SQLite ping 실패 시 503 반환 — LB/모니터가 죽은 DB의 패널을 unhealthy로 인지
- **백그라운드 수집**: 60초 간격 메트릭 히스토리 수집 (SQLite 저장, 24시간 롤링)
- **세션 정리**: 1분 간격 유휴 터미널 세션 자동 정리
- **SPA 라우팅**: 모든 경로에 대해 `index.html` 폴백 제공 (API/WS 경로 제외)
- **CORS**: 개발 모드용 localhost:5173 허용
- **코드 스플리팅**: 모든 페이지 컴포넌트를 `React.lazy()`로 지연 로딩하여 초기 번들 크기 최소화
- **SetupGuard 캐싱**: 초기 설정 확인 API를 모듈 레벨 변수로 캐싱하여 불필요한 반복 호출 방지
- **버전 API 제공**: 서버 빌드 시 주입된 버전 정보를 `/api/v1/system/info` 응답에 포함 (`DashboardHandler.Version`)
- **Compose 디렉토리 스캔**: 스택 루트(`server.stacks_path`, 기본 `/opt/stacks`)를 스캔하여 기존 Compose 프로젝트 자동 발견

---

## CLI 커맨드

SFPanel 바이너리는 서버 실행 외에도 관리 명령을 지원합니다.

| 커맨드 | 설명 |
|--------|------|
| `sfpanel [config.yaml]` | 패널 서버 시작 (기본 설정: `config.yaml`) |
| `sfpanel version` | 버전 정보 출력 (버전, 커밋 해시, 빌드 날짜) |
| `sfpanel update` | GitHub Releases에서 최신 버전 다운로드 및 자동 업데이트. 현재 아키텍처(amd64/arm64) 자동 감지. systemd 서비스 실행 중이면 자동 재시작. |
| `sfpanel reset` | 데이터베이스 삭제 및 초기화 (셋업 위저드로 복귀). 확인 프롬프트(y/N) 표시. |
| `sfpanel reset-password [--user NAME]` | 현재 비밀번호 없이 새 비밀번호 설정(root, 실행 중인 매니저). 터미널에서 두 번 입력받거나 stdin 한 줄을 읽는다. 클러스터면 리더를 거쳐 모든 매니저에 반영되고, 2FA는 그대로다. 에이전트에서는 거부. |
| `sfpanel cluster init [--name]` | 새 클러스터 초기화 (CA 생성, Raft 부트스트랩) |
| `sfpanel cluster join ADDR TOKEN --ca FINGERPRINT` | 기존 클러스터 참가 (FINGERPRINT = 리더 토큰 화면의 CA 지문) |
| `sfpanel cluster leave` | 클러스터 탈퇴 (단독 모드 복귀) |
| `sfpanel cluster status` | 클러스터 상태 확인 |
| `sfpanel cluster token [--ttl]` | 참가 토큰 생성 |
| `sfpanel cluster remove NODE_ID` | 노드 제거 |
| `sfpanel cluster convert NODE_ID` | 매니저를 같은 ID의 에이전트로 전환 (서비스 실행 중, 리더가 실행) |
| `sfpanel cluster promote NODE_ID` | 에이전트를 같은 ID의 매니저로 승격 (서비스 실행 중, 리더가 실행) |
| `sfpanel cluster list` | 클러스터 멤버 목록 (역할 + 헬스) |
| `sfpanel cluster leader-transfer NODE_ID` | 리더십 이전 (graceful drain용) |
| `sfpanel cluster reissue-cert` | 노드 인증서 무중단 재발급 (핫 리로드). CA 교체 중(`ca.crt`에 CA가 둘)에는 거부 |
| `sfpanel cluster rotate jwt\|proxy\|agent-keys` | 클러스터 JWT 키 / 매니저 내부 프록시 비밀 / 에이전트 키 교체 (서비스 실행 중, 리더가 실행) |
| `sfpanel cluster rotate ca [--phase-timeout D]` · `rotate abort` | 클러스터 CA 교체 시작 / `promote` 전까지 중단 |
| `sfpanel cluster rotate status` | 비밀 교체의 노드별 상태 |
| `sfpanel help` | 사용법 도움말 출력 |

**update 동작 과정:**
1. GitHub API에서 최신 릴리즈 버전 조회
2. 현재 버전과 비교 (동일하면 "Already up to date" 출력)
3. 사용자 확인(y/N) 후 바이너리 다운로드 (tar.gz) — cosign 서명 검증 (컷오프 이후 릴리즈에 서명 자산이 없으면 다운그레이드 방지를 위해 거부)
4. 현재 바이너리를 백업하고 atomic replace (`.new` 임시 파일 → rename) — 웹 업데이트와 동일한 **롤백 watchdog** 장전 (실패 시 이전 바이너리 복원)
5. systemd 서비스 활성 상태이면 `systemctl restart sfpanel` 자동 실행
