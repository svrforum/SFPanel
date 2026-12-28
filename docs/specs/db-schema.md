# SFPanel DB 스키마

> 테이블 목록 확인: 2026-11-14 · 기준 버전: v0.86.0 + 미출시 terminal_prefs (테이블 21개 수록, 최신 마이그레이션 ID 41)
>
> **이 문서의 테이블별 컬럼 정의는 v0.9.0 시점**입니다. v0.10.0 이후 추가/변경된 항목은 `internal/db/migrations.go`(현재 ID 8–41)와 본 문서 하단 § 마이그레이션 이력의 "v4 이후" 단락을 참조하세요. 권한 있는 출처는 코드입니다.

## 개요

- **DB 엔진**: SQLite (드라이버: `modernc.org/sqlite`, CGO-free 순수 Go 구현)
- **DB 파일 경로**: 설정 파일(`config.yaml`)의 `database.path` 값 (기본값: `./sfpanel.db`, 운영 권장: `/var/lib/sfpanel/sfpanel.db`). 환경 변수 `SFPANEL_DB_PATH`로 오버라이드 가능.
- **연결 DSN 프래그마** (`internal/db/sqlite.go`):
  - `journal_mode(WAL)` — Write-Ahead Logging, 동시 읽기 지원 (연결 후 `PRAGMA journal_mode;`로 명시적 검증, 다를 경우 `PRAGMA journal_mode=WAL` 재설정)
  - `busy_timeout(5000)` — 잠금 대기 5초
  - `foreign_keys(on)` — (현재 FK 제약 없음, 향후 대비)
  - `synchronous(NORMAL)` — 성능·안정성 균형
  - `mmap_size(268435456)` — 메모리 매핑 256MB
  - `cache_size(-8000)` — 페이지 캐시 8MB
- **연결 풀**: `db.SetMaxOpenConns(4)` — WAL 모드에서 다중 reader가 단일 writer와 병행하도록 4 커넥션 허용 (구버전의 단일 연결 정책에서 확대).
- **마이그레이션 방식**: `db.Open()` 호출 시 `RunMigrations()` 자동 실행. 적용된 각 마이그레이션 ID를 `schema_migrations` 테이블에 기록해 재실행 시 이미 적용된 작업을 건너뜀(멱등). 사전 버전 추적이 없던 호스트는 boot 시 기존 객체를 "적용됨"으로 backfill. 각 마이그레이션은 개별 트랜잭션으로 실행된다.

### 소스 파일

| 파일 | 역할 |
|------|------|
| `internal/db/sqlite.go` | DB 연결 열기, WAL 모드 설정, 마이그레이션 실행 |
| `internal/db/migrations.go` | DDL 문 정의 및 순차 실행 |

---

## 테이블

총 10개 테이블 + SQLite 내부 테이블 1개 (sqlite_sequence)

> **참고**: `sites` 테이블은 v0.3에서 제거됨 (Nginx 가상호스트 기능 폐기). `metrics_history` 테이블이 v0.2에서 추가됨. `alert_channels`, `alert_rules`, `alert_history` 테이블이 v0.7에서 추가됨.

### admin

관리자 계정 정보. 단일 관리자(Single Admin) 모델로, 최초 셋업 위저드에서 1개의 계정만 생성됨. 이미 계정이 존재하면 추가 생성 불가.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | 자동 | PK, AUTOINCREMENT | 관리자 고유 ID |
| username | TEXT | O | - | UNIQUE | 관리자 로그인 아이디 |
| password | TEXT | O | - | - | bcrypt 해시된 비밀번호 |
| totp_secret | TEXT | - | NULL | - | TOTP 2FA 시크릿 키 (NULL이면 2FA 미설정) |
| recovery_codes | TEXT | - | NULL | - | 2FA 복구 코드 해시 JSON 배열(미사용분만; 마이그레이션 35). 클러스터 계정은 동일 목록을 Raft FSM(`RecoveryCodes` 맵)에 저장 |
| credentials_at | INTEGER | O | 0 | - | 자격 증명 세대(마이그레이션 50): 비밀번호·2FA 시크릿이 바뀔 때마다 커지는 수(유닉스 초 기반). 접근 토큰은 발급 당시의 세대를 담고, 현재 세대보다 낮으면 거절됨. 클러스터가 가진 계정은 Raft FSM의 `credentials_at`을 씀 |
| created_at | DATETIME | - | CURRENT_TIMESTAMP | - | 계정 생성 시각 (UTC) |

**자동 인덱스:**
- `sqlite_autoindex_admin_1` — `username` UNIQUE 인덱스

**사용처:**
- `feature/auth/handler.go` — 로그인 인증 (`SELECT id, password, totp_secret`), 비밀번호 변경 (`UPDATE password`), 2FA 설정 (`UPDATE totp_secret`), 셋업 상태 확인 (`SELECT COUNT(*)`), 초기 계정 생성 (`INSERT`)

---

### sessions

JWT 토큰 세션 관리 테이블. 스키마는 정의되어 있으나, 현재 코드에서는 JWT 토큰을 stateless 방식으로 검증하고 있어 이 테이블에 대한 INSERT/SELECT/DELETE 로직은 아직 구현되지 않음 (향후 토큰 블랙리스트/리프레시 토큰 용도로 예약).

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | 자동 | PK, AUTOINCREMENT | 세션 고유 ID |
| token_hash | TEXT | O | - | UNIQUE | JWT 토큰의 해시값 (원본 저장 방지) |
| expires_at | DATETIME | O | - | - | 세션 만료 시각 |

**자동 인덱스:**
- `sqlite_autoindex_sessions_1` — `token_hash` UNIQUE 인덱스

**사용처:**
- 현재 미사용 (스키마만 존재). 향후 토큰 무효화(revocation) 또는 리프레시 토큰 구현 시 활용 예정.

---

### compose_projects

Docker Compose 프로젝트 메타데이터. YAML 파일은 디스크(`/var/lib/sfpanel/compose/{name}/docker-compose.yml`)에 저장되며, DB에는 프로젝트 메타정보만 기록.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | 자동 | PK, AUTOINCREMENT | 프로젝트 고유 ID |
| name | TEXT | O | - | UNIQUE | 프로젝트명 (디렉토리명으로도 사용) |
| yaml_path | TEXT | O | - | - | docker-compose.yml 파일의 절대 경로 |
| status | TEXT | - | 'stopped' | - | 프로젝트 상태 (`running`, `stopped`) |
| created_at | DATETIME | - | CURRENT_TIMESTAMP | - | 프로젝트 등록 시각 (UTC) |

**자동 인덱스:**
- `sqlite_autoindex_compose_projects_1` — `name` UNIQUE 인덱스

**사용처:**
- `feature/compose/handler.go` — 프로젝트 CRUD (`INSERT`, `SELECT`, `DELETE`), 상태 업데이트 (`UPDATE status` to `running`/`stopped`), 목록 조회 (`SELECT ... ORDER BY id`)

---

### settings

키-값 기반 애플리케이션 설정 저장소. 런타임에 변경 가능한 설정을 관리.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| key | TEXT | - | - | PK | 설정 키 (예: `terminal_timeout`) |
| value | TEXT | O | - | - | 설정 값 (문자열로 저장) |

**자동 인덱스:**
- `sqlite_autoindex_settings_1` — `key` PRIMARY KEY 인덱스

**알려진 설정 키:**

| key | 기본값 (코드) | 설명 |
|-----|---------------|------|
| `terminal_timeout` | `"30"` | 터미널 세션 유휴 타임아웃 (분 단위, 0=무제한) |
| `max_upload_size` | `"1024"` | 파일 업로드 최대 크기 (MB 단위). `feature/files/handler.go`에서 참조 |
| `appstore_cache` | — | 앱 스토어 카탈로그 캐시 (JSON 문자열) |
| `appstore_installed_<appID>` | — | 설치된 앱별 메타데이터 (동적 키, 앱스토어 설치 시 INSERT, 제거 시 DELETE). `<appID>`는 앱스토어 카탈로그의 앱 식별자 |

**사용처:**
- `feature/settings/handler.go` — 전체 설정 조회 (`SELECT key, value`), 설정 저장 (`INSERT ... ON CONFLICT DO UPDATE`, UPSERT 패턴), 개별 설정 읽기 (`SELECT value WHERE key = ?`)
- `feature/appstore/handler.go` — 카탈로그 캐시 저장/조회, 설치 기록 관리
- `feature/compose/handler.go` — Compose 스택 삭제 시 매칭되는 `appstore_installed_*` 엔트리 정리
- `feature/files/handler.go` — 업로드 크기 제한 조회

---

### custom_log_sources

사용자 정의 로그 소스 관리 테이블. 기본 제공 시스템 로그 소스 외에 사용자가 직접 추가한 커스텀 로그 파일 경로를 저장.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | 자동 | PK, AUTOINCREMENT | 로그 소스 고유 ID |
| source_id | TEXT | O | - | UNIQUE | 로그 소스 식별자 (내부 키, 예: `custom_myapp`) |
| name | TEXT | O | - | - | 로그 소스 표시명 (예: `My App Log`) |
| path | TEXT | O | - | - | 로그 파일 절대 경로 (예: `/var/log/myapp/app.log`) |
| created_at | DATETIME | - | CURRENT_TIMESTAMP | - | 로그 소스 등록 시각 (UTC) |

**자동 인덱스:**
- `sqlite_autoindex_custom_log_sources_1` — `source_id` UNIQUE 인덱스

**사용처:**
- `feature/logs/handler.go` — 커스텀 로그 소스 목록 조회 (`SELECT source_id, name, path`), 로그 소스 추가 (`INSERT INTO custom_log_sources`), 로그 소스 삭제 (`DELETE FROM custom_log_sources WHERE id = ?`), 기본 시스템 로그 소스와 병합하여 전체 소스 목록 제공

---

### metrics_history

시스템 메트릭 히스토리. **60초** 간격으로 CPU/메모리 사용률을 기록하여 24시간 시계열 차트에 활용. `monitor/history.go`에서 관리 (`historyInterval = 60 * time.Second`).

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| time | INTEGER | - | - | PK | Unix timestamp (**밀리초** 단위, `time.Now().UnixMilli()`) |
| cpu | REAL | O | - | - | CPU 사용률 (0.0~100.0) |
| mem_percent | REAL | O | - | - | 메모리 사용률 (0.0~100.0) |

**사용처:**
- `monitor/history.go` — 60초 간격 메트릭 기록 (`INSERT OR REPLACE`), 24시간 이전 데이터 자동 삭제 (`DELETE ... WHERE time <= ?`), 히스토리 조회 (`SELECT ... ORDER BY time ASC`)
- `feature/monitor/handler.go` — `/api/v1/system/metrics-history` 응답 데이터

**보존 정책:** 24시간 롤링 윈도우 (~1,440 포인트 @ 60초 간격). 24시간보다 오래된 행은 수집 시점에 `DELETE` 수행. 별도의 포인트 수 상한은 없음 (시간 기반 정리만 사용).

---

### audit_logs

API 요청 감사 로그 테이블. 모든 인증된 API 요청의 메서드, 경로, 상태 코드, 클라이언트 IP, 사용자명을 기록. 클러스터 환경에서는 노드 ID도 추적.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | 자동 | PK, AUTOINCREMENT | 로그 고유 ID |
| username | TEXT | O | `''` | - | 요청한 사용자명 (JWT에서 추출) |
| method | TEXT | O | - | - | HTTP 메서드 (GET, POST, PUT, DELETE, PATCH) |
| path | TEXT | O | - | - | 요청 경로 (예: `/api/v1/docker/containers`) |
| status | INTEGER | O | `0` | - | HTTP 응답 상태 코드 (200, 400, 500 등) |
| ip | TEXT | O | `''` | - | 클라이언트 IP 주소 |
| node_id | TEXT | O | `''` | - | 클러스터 노드 ID (단일 서버 시 빈 문자열) |
| created_at | DATETIME | - | CURRENT_TIMESTAMP | - | 로그 기록 시각 (UTC) |

**인덱스:**
- `idx_audit_logs_created_at` — `created_at` 컬럼 인덱스 (시간 기반 조회 성능 최적화)

**마이그레이션 이력:**
- v0.5: 초기 테이블 생성 (id, username, method, path, status, ip, created_at)
- v0.5.5: `node_id` 컬럼 추가 (`ALTER TABLE audit_logs ADD COLUMN node_id TEXT NOT NULL DEFAULT ''`)

**사용처:**
- `api/middleware/audit.go` — AuditMiddleware에서 인증된 **비-GET/HEAD/OPTIONS** 요청만 자동 기록 (`INSERT`, 비동기). `/api/v1/auth/login`, `/api/v1/auth/setup`은 제외 (비밀번호 보호). 알림을 받을 대화방 찾기(`POST /api/v1/alerts/connection/telegram`)는 거절된 것만 기록
- `feature/audit/handler.go` — 감사 로그 목록 조회 (`SELECT ... ORDER BY id DESC LIMIT ? OFFSET ?`), 페이지네이션 지원 (page, limit 파라미터)
- `feature/audit/handler.go` — 감사 로그 전체 삭제 (`DELETE FROM audit_logs`)

**보존 정책:** 최대 50,000행. 초과 시 가장 오래된 10,000행을 삭제 (AuditMiddleware가 5분 주기로 정리).

---

### alert_channels

알림 채널 설정 테이블. Discord, Telegram 등 알림을 전송할 대상 채널을 관리.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | 자동 | PK, AUTOINCREMENT | 채널 고유 ID |
| type | TEXT | O | - | - | 채널 유형 (`discord`, `telegram`) |
| name | TEXT | O | - | - | 채널 표시명 |
| config | TEXT | O | - | - | 채널 설정 (JSON, 유형별 다름) |
| enabled | INTEGER | - | 1 | - | 활성화 여부 (0=비활성, 1=활성) |
| created_at | DATETIME | - | CURRENT_TIMESTAMP | - | 생성 시각 (UTC) |

**config JSON 형식 (유형별):**

| type | config 예시 |
|------|-------------|
| `discord` | `{"webhook_url":"https://discord.com/api/webhooks/..."}` |
| `telegram` | `{"bot_token":"123456:ABC-DEF...","chat_id":"-1001234567890"}` |

**사용처:**
- `feature/alert/handler.go` — 채널 CRUD (`INSERT`, `SELECT`, `UPDATE`, `DELETE`), 테스트 전송 (`POST /alerts/channels/:id/test`)
- `feature/alert/manager.go` — 알림 발송 시 활성화된 채널 조회 (`SELECT ... WHERE enabled = 1`)

---

### alert_rules

알림 규칙 정의 테이블. CPU/메모리/디스크 사용률 등의 조건을 감시하여 임계치 초과 시 지정된 채널로 알림을 전송.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | 자동 | PK, AUTOINCREMENT | 규칙 고유 ID |
| name | TEXT | O | - | - | 규칙명 |
| type | TEXT | O | - | - | 감시 대상 (`cpu`, `memory`, `disk`, `container_down`, `container_oom`, `container_restart_loop`, `container_unhealthy`). v0.78.19까지 저장되던 `service`/`login`/`package`는 평가되지 않음 (#132) |
| condition | TEXT | O | - | - | 조건 (JSON, 예: `{"operator":">","threshold":90}`). 필드는 `operator`(>/</>=/<=)와 `threshold`(float, 0~100) 두 개. `manager.go:ruleCondition` 구조 |
| channel_ids | TEXT | O | `'[]'` | - | 알림 대상 채널 ID 배열 (JSON) |
| severity | TEXT | - | `'warning'` | - | 심각도 (`info`, `warning`, `critical`) |
| cooldown | INTEGER | - | 300 | - | 재알림 방지 쿨다운 (초) |
| node_scope | TEXT | - | `'all'` | - | 노드 범위 (`all`, `specific`) |
| node_ids | TEXT | - | `'[]'` | - | 대상 노드 ID 배열 (JSON, `node_scope=specific` 시) |
| enabled | INTEGER | - | 1 | - | 활성화 여부 |
| created_at | DATETIME | - | CURRENT_TIMESTAMP | - | 생성 시각 (UTC) |

**사용처:**
- `feature/alert/handler.go` — 규칙 CRUD. `type`은 평가되는 것만 받고(그 밖의 타입으로 저장된 규칙은 삭제만 됨), `condition` JSON 유효성은 `json.Valid()`로만 검증
- `feature/alert/manager.go` — **60초 주기**로 조건 평가 (`Start()` 고루틴), 활성 규칙 조회 (`SELECT ... WHERE enabled = 1`), 임계치 초과 시 매칭 채널로 발송 및 `alert_history` 기록. `cooldown` 내 중복 발송 억제 (메모리 상태)

---

### alert_history

알림 발송 이력 테이블. 규칙 조건이 트리거될 때마다 발송 내역을 기록.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | 자동 | PK, AUTOINCREMENT | 이력 고유 ID |
| rule_id | INTEGER | - | - | - | 트리거된 규칙 ID |
| rule_name | TEXT | - | - | - | 규칙명 (규칙 삭제 후에도 이력 보존) |
| type | TEXT | - | - | - | 알림 유형 (`cpu`, `memory`, `disk`) |
| severity | TEXT | - | - | - | 심각도 |
| message | TEXT | - | - | - | 알림 메시지 본문 |
| node_id | TEXT | - | `''` | - | 트리거된 노드 ID (클러스터 환경) |
| sent_channels | TEXT | - | `'[]'` | - | 실제 전송된 채널 ID 배열 (JSON) |
| created_at | DATETIME | - | CURRENT_TIMESTAMP | - | 발송 시각 (UTC) |

**인덱스:**
- `idx_alert_history_created_at` — `created_at` 컬럼 인덱스 (시간 기반 조회 성능 최적화)

**사용처:**
- `feature/alert/manager.go` — 알림 발송 시 이력 기록 (`INSERT`). `sent_channels`에는 **실제 전송에 성공한** 채널 ID 배열만 저장
- `feature/alert/handler.go` — 이력 조회 (`SELECT ... ORDER BY id DESC LIMIT ? OFFSET ?`), 이력 전체 삭제 (`DELETE FROM alert_history`)

**보존 정책:** 자동 정리 없음. 관리자가 UI에서 수동으로 삭제해야 함.

**주의:** `rule_id`는 `alert_rules.id`를 논리적으로 참조하지만 FK 제약은 없음 — 규칙이 삭제되어도 이력은 보존됨 (`rule_name` 컬럼에 규칙명 스냅샷).

---

### attention_items

이 서버에서 확인할 것(`GET /system/attention`) 하나에 한 행(마이그레이션 51). 항목이 시작한 때와, 누가 치워 두었는지를 기억합니다. 원천을 읽었는데 없으면 지웁니다. 시각은 Unix 밀리초.

| 컬럼 | 타입 | 설명 |
|------|------|------|
| `kind`, `subject` | TEXT | 종류와 대상(컨테이너 이름, 마운트 지점, 유닛 이름). 기본 키 |
| `since` | INTEGER | 시작한 때. 알 수 없는 것은 처음 본 때 |
| `seen_at` | INTEGER | 패널이 처음 본 때. `since`보다 하루 넘게 뒤이면 알림을 보내지 않는다 |
| `mark` | TEXT | 같은 일인지 가르는 표시: `problem`(90%를 넘은 디스크), `not_start`(시작하지 못한 컨테이너) |
| `dismissed_at` | INTEGER | 치워 둔 때, 아니면 0 |
| `dismissed_level` | REAL | 치워 둔 때의 디스크 사용률 |

### attention_muted

계속 숨긴 것(마이그레이션 53). `kind`와 `subject`가 기본 키이고, 일이 끝나도 지우지 않습니다.

### alert_connection

클러스터에 속하지 않은 패널의 알림 연결(마이그레이션 52): 패널이 스스로 보내는 알림이 가는 곳과 지금까지 보낸 것. 많아야 한 행. 클러스터에서는 이 표를 쓰지 않고 매니저들의 복제 상태(Raft 설정 `alerts/connection`·`alerts/state`)에 같은 JSON을 둔다. `settings` 표에 두지 않는 이유: `GET /settings`가 그 표의 모든 행을 돌려준다.

| 컬럼 | 타입 | NOT NULL | 기본값 | 제약조건 | 설명 |
|------|------|----------|--------|----------|------|
| id | INTEGER | - | - | PK, `CHECK (id = 1)` | 늘 1 |
| settings | TEXT | O | - | - | 연결(`notify.Connection`의 JSON): 종류, **봇 토큰이나 웹훅 주소(평문)**, 대화방, 링크에 쓸 주소, 언어, 끈 종류, 처음 연결한 때 |
| state | TEXT | O | `'{}'` | - | 그 연결로 보낸 것(`notify.State`의 JSON). `connection`이 `settings`의 `id`와 다르면 없는 것으로 읽는다 |

**생기고 없어지는 때:**
- 연결을 끊으면 행은 남고 `settings`에 처음 연결한 때(`first_at`)만 남는다. 다시 이은 연결은 처음이 아니므로 그사이에 생긴 문제를 알리기 위해서다. 토큰과 보낸 것은 지운다.
- 클러스터를 만들면 복제 상태로 옮기고, 설정 파일이 저장된 뒤 행을 지운다. 가입하면 가입이 끝난 뒤 지운다. 떠나거나 해제하면 클러스터의 것을 다시 이 표에 적는다. 끊긴 연결이 남긴 `first_at`도 두 방향 모두 함께 옮긴다. 에이전트로 시작하면 지운다 (`docs/specs/cluster-ops.md`의 "The alert connection").
- 백업에 토큰까지 들어간다 (`alert_channels`의 토큰과 같다). 클러스터의 연결은 백업에 들어가지 않는다.

**사용처:**
- `internal/notify/connection.go` — 읽기·쓰기(`LoadLocal`, `StoredLocal`, `SaveLocal`, `SaveLocalState`, `CutLocal`, `DropLocal`)
- `internal/feature/alert/connection.go` — `/alerts/connection` 라우트
- `internal/cluster/alert_store.go` — 클러스터를 만들고 떠날 때 옮기기

---

### sqlite_sequence (SQLite 내부)

SQLite의 AUTOINCREMENT 시퀀스를 추적하는 내부 시스템 테이블. `AUTOINCREMENT`를 사용하는 테이블마다 자동 생성됨.

| 컬럼 | 타입 | 설명 |
|------|------|------|
| name | TEXT | 테이블명 |
| seq | INTEGER | 해당 테이블의 마지막 AUTOINCREMENT 값 |

---

## 마이그레이션 이력

마이그레이션은 `internal/db/migrations.go`의 `migrations` 슬라이스에 DDL 문이 순서대로(ID 1–41) 정의됨. 적용된 ID는 `schema_migrations` 테이블에 기록되어 재실행 시 건너뜀(append-only — 출시된 마이그레이션은 절대 재번호/수정하지 않음).

### v1: 초기 스키마

단일 마이그레이션 배치로 7개 테이블 생성:

1. **admin** — 관리자 계정 (단일 사용자)
2. **compose_projects** — Docker Compose 프로젝트 메타데이터
3. **sessions** — JWT 세션 관리 (예약)
4. **settings** — 키-값 설정 저장소
5. **custom_log_sources** — 사용자 정의 로그 소스
6. **metrics_history** — 시스템 메트릭 24시간 히스토리
7. **audit_logs** — API 요청 감사 로그 (메서드/경로/상태/IP/사용자명/노드ID)

### v2: 클러스터 지원

- `audit_logs` 테이블에 `node_id TEXT NOT NULL DEFAULT ''` 컬럼 추가
- `idx_audit_logs_created_at` 인덱스 생성

### v3: 알림 시스템

- `alert_channels` 테이블 생성 (이메일, Webhook, Discord 채널)
- `alert_rules` 테이블 생성 (조건 기반 알림 규칙)
- `alert_history` 테이블 생성 (알림 발송 이력)
- `idx_alert_history_created_at` 인덱스 생성

### v4 이후 (migrations.go ID 8 이상, v0.11.x 이후)

권한 있는 출처는 `internal/db/migrations.go`. 본 단락은 변경 이력 요약입니다.

- **ID 8–9** — `audit_logs` 인덱스 + 보존(retention) 보강
- **ID 10–13** — 알림 시스템 인덱스 보강 (`idx_alert_history_created_at` 등)
- **ID 14–15** — `refresh_tokens` 테이블 + `idx_refresh_tokens_username` (v0.11.2 refresh-token 회전)
- **ID 16** — `container_metrics_history` (v0.12.0 Theme F: 컨테이너별 CPU/메모리 30초 샘플 × 24시간 보존)
- **ID 17–19** — `container_events` 테이블 + `(container_id, ts DESC)`, `(ts DESC)` 인덱스 (v0.12.0 Theme F: 도커 이벤트 타임라인, 8개 이벤트 타입)
- **ID 20** — `docker_volume_usage` (Theme B Phase 1: 볼륨×디스크 사용량 캐시)
- **ID 21–23** — `image_signatures` 테이블 + 2개 인덱스. **데드 스키마**: v0.13.0에서 Cosign 이미지 검증 기능을 제거했지만, append-only 마이그레이션 정책에 따라 테이블은 그대로 유지. 읽기/쓰기 모두 없음. 새로운 검증 계열 기능을 추가할 경우 별도 테이블을 사용할 것.
- **ID 24–26** — `refresh_tokens.family_id TEXT NOT NULL DEFAULT ''` + `refresh_tokens.consumed_at DATETIME` + `idx_refresh_tokens_family` 인덱스 (v0.13.2 OWASP 토큰 재사용 탐지). `family_id`는 로그인마다 발급되는 32-hex 식별자로 한 체인 안의 회전을 묶음. `consumed_at`은 소비된 토큰의 tombstone 타임스탬프 — `Refresh` 핸들러가 tombstone에 대한 재사용을 보면 같은 `family_id`의 모든 토큰을 삭제(전 세션 무효화). 24시간이 지난 tombstone은 `pruneRefreshTokens`가 자동 정리.
- **ID 27** — `audit_logs.protected INTEGER NOT NULL DEFAULT 0`. 보호 표시된 행(`protected = 1`)은 운영자가 감사 로그를 비울 때도 보존 — 보존 pruner와 수동 clear 모두 `WHERE protected = 0`으로 범위를 한정.
- **ID 28–29** — `audit_logs` 인덱스 보강: `(username, created_at DESC)`(사용자별 필터)와 `(protected, created_at)`(보호 행 보존 쿼리).
- **ID 30–31** — `container_metrics_history(ts)`, `alert_history(rule_id, created_at DESC)` 인덱스 (보존 정리·규칙별 조회 가속).
- **ID 32** — `metrics_history.disk_percent REAL NOT NULL DEFAULT 0`. 메트릭 히스토리에 디스크 사용률 열 추가.
- **ID 33–34** — `backup_schedule` 테이블 + 기본 행(`id=1`, `enabled=0`, `interval_hours=24`, `retention=7`). 단일 행으로 예약 백업 설정을 보관.
- **ID 35** — `admin.recovery_codes TEXT`. 2FA 복구 코드(단일 사용, 해시 저장)를 admin 행에 보관.
- **ID 36** — `ai_sessions` (v0.73.0 AI 워크스페이스). 패널이 관리하는 tmux 세션의 식별자·도구·제목·실행 계정·작업 디렉터리. 생존 여부는 tmux가 진실이고 이 표는 신원과 이력만 보관 — `ended_at`이 채워진 행은 "다시 시작" 후보로 남는다. 노드 로컬(FSM 복제 없음).
- **ID 37** — `ai_sessions.profile TEXT NOT NULL DEFAULT ''`. 세션이 사용할 도구 설정 디렉터리(프로파일) 이름. 빈 문자열은 도구의 기본 디렉터리(`~/.codex`, `~/.claude`)를 뜻하며, 마이그레이션 이전의 모든 행이 이미 그 의미다. 실제 디렉터리는 `<계정 홈>/.sfpanel-ai/<도구>/<이름>`.
- **ID 38** — `ai_sessions.launch TEXT NOT NULL DEFAULT ''`. 세션을 시작할 때 고른 실행 옵션의 JSON(`ai.LaunchOptions` — 이어서 하기·승인 모드·샌드박스·위험 플래그·모델·추가 인자). 빈 문자열은 "도구를 옵션 없이 그대로 시작"이라는 뜻이고, 마이그레이션 이전의 모든 행이 이미 그 의미다. argv 문자열이 아니라 **고른 값**을 저장한다 — 나중에 CLI 플래그 이름이 바뀌어도 과거 행이 실행 불가능한 명령으로 굳지 않게 하려는 것이고, argv는 spawn 시점에 도구별 순수 함수(`toolArgv`)가 만든다.
- **ID 39** — `task_jobs` (그룹 작업의 노드 쪽). 리더의 작업 엔진이 이 노드에 보낸 단계 하나("작업 잡")의 기록: `id`(잡 ID = `<실행 ID>-<단계 번호>`, 단계는 0부터), `run_id`, `task`, `step`, `kind`(`packages`·`service`·`command`·`file`·`stack`·`reboot`), `spec`(받은 `tasks.JobSpec`의 JSON), `status`(`running`·`rebooting`·`succeeded`·`failed`·`interrupted`·`cancelled`), `changed`, `exit_code`(NULL 가능), `summary`, `unit`(잡이 도는 systemd 유닛, 없으면 `''`), `boot_id`(시작한 부팅), `username`(운영자), `started_at`·`ended_at`(UTC, 나노초까지 고정 폭 텍스트라 문자열로 정렬된다). 출력은 표가 아니라 `/var/log/sfpanel/task-jobs/<id>.log`(0600, 디렉터리 0700) 파일. `running`·`rebooting` 행이 있으면 노드는 다른 잡을 받지 않는다(409 `TASK_NODE_BUSY`) — 기록이 잠금이라 패널이 재시작해도 유지된다. 같은 ID는 다시 만들지 않고 있는 잡을 돌려준다. 부팅 때 `running` 행은 유닛이 살아 있으면 그대로, 끝났으면 로그 마지막 줄의 `[sfpanel-task] exit=<n>`으로, 표시가 없거나 유닛이 없으면 `interrupted`로 정리된다. `rebooting` 행(재부팅 단계가 `systemd-run --on-active=5`로 재부팅을 예약한 잡)은 부팅 ID가 `boot_id`와 다르면 `succeeded`, 같으면 단계의 대기 시간이 지날 때까지 기다리다 `failed`가 된다. 노드 로컬(FSM 복제 없음).
- **ID 40** — `idx_task_jobs_started_at` — `task_jobs(started_at)` 인덱스. 잡을 시작할 때마다 도는 보존 정리(최근 200개, 30일)가 이 열로 고른다.
- **ID 41** — `terminal_prefs` (터미널 페이지의 개인 설정). `key TEXT PRIMARY KEY`, `value TEXT NOT NULL`(JSON), `updated_at`. 행은 둘뿐이다: `snippets`(다시 보낼 글의 목록 — `[{kind, body}]`, kind는 `agent`·`shell`, 100개·각 2000자까지)와 `keysets`(터미널 아래 키 줄의 구성 — `{agent: [[키…]…], shell: […]}`, 종류별 6쪽 × 7키까지, 키는 `{id}` 또는 `{label, text, enter}`). `internal/feature/ai/prefs.go`가 형태와 한도만 검증하고, 어떤 키가 있는지는 페이지가 안다. 노드 로컬(FSM 복제 없음) — 페이지는 보고 있는 노드가 아니라 **접속한 노드**에 묻는다. `settings` 표를 쓰지 않는 이유: `GET /settings`가 그 표의 모든 행을 돌려주는데 이 값은 수백 KB까지 된다. 읽을 수 없거나 한도를 넘는 행은 빈 값으로 응답한다(잘못된 행 하나가 터미널을 막지 않게).
- **ID 42** — `lan_scans` (LAN 스캔, `internal/feature/lanscan`). `network TEXT PRIMARY KEY`(스캔한 망의 CIDR, 예: `10.20.30.0/24`), `result TEXT NOT NULL`(`lanscan.Result`의 JSON — 망·인터페이스·이 노드의 주소·게이트웨이·포트 확인 여부·시작/끝 시각·기기 목록, `GET /network/scan`의 `results[]` 한 항목과 같은 모양), `finished_at TEXT NOT NULL`(끝난 시각, RFC 3339 UTC). 망마다 **마지막 성공** 결과 한 행: nmap이 `<runstats><finished exit="success">`까지 쓴 스캔만 저장하고, 실패·시간 초과·취소된 스캔은 쓰지 않아 이전 행이 남는다. 응답에는 지금 붙어 있는 망의 행만 나가며, 더는 붙어 있지 않은 망의 행도 지우지 않는다(망 하나에 한 행뿐). 읽을 수 없는 행은 건너뛴다. 노드 로컬(FSM 복제 없음).
- **ID 43** — `lan_devices` (LAN 기기 대장, `internal/feature/lanscan/registry.go`). MAC 하나에 한 행: `mac TEXT PRIMARY KEY`(소문자), 운영자가 적은 이름표 `name`·`note`·`kind`(`''`·`router`·`switch`·`ap`·`server`·`nas`·`pc`·`phone`·`tv`·`camera`·`printer`·`iot`·`other`)와 `labelled_at`(마지막으로 고친 때, RFC 3339; 한 번도 안 적었으면 `''`), `acked`(새 기기 표시를 운영자가 확인함, 0/1), 마지막으로 본 모습 `network`·`ip`·`vendor`·`hostname`, `first_seen`·`last_seen`(RFC 3339 UTC). 모두 `NOT NULL DEFAULT ''`(`acked`는 0). 성공한 스캔마다 MAC이 있는 기기를 upsert한다 — `vendor`·`hostname`은 빈 값으로 덮지 않고, `first_seen`은 처음 한 번만. 다른 노드가 본 기기에 이름표를 달면 이 노드가 본 적 없는 MAC도 행이 생긴다(보인 적 없는 칸은 `''`). 이름표가 없고(`labelled_at = ''`) 14일 넘게 안 보인 행은 스캔이 끝날 때 지운다(망마다 임의 MAC을 쓰는 휴대폰이 쌓이지 않게). 이름표가 있는 행은 운영자가 지울 때까지 남는다. 노드 로컬(FSM 복제 없음) — 여러 노드의 대장은 화면이 MAC으로 합친다.
- **ID 44** — `lan_claims` (주소를 쓴 기간, IP 충돌 판정용). `(network, ip, mac)` PK, `first_at`·`last_at`(RFC 3339 UTC). 같은 MAC이 그 주소로 24시간 안에 다시 보이면 `last_at`만 늘리고, 처음이거나 24시간 넘게 안 보였다가 다시 보이면 `first_at = last_at = 지금`으로 새로 잡는다. 두 MAC의 `[first_at, last_at]`이 겹치면 충돌이다(DHCP가 주소를 넘겨준 것은 겹치지 않는다). `last_at`이 48시간보다 오래된 행은 스캔이 끝날 때 지운다. 기기를 지우면 그 MAC의 행도 지운다. 노드 로컬.
- **ID 45** — `lan_schedules` (망별 주기 스캔). `network TEXT PRIMARY KEY`(CIDR), `interval_minutes`(0=끔, 15·60·360·1440), `ports_daily`(0/1, 하루 한 번 포트도 확인), `known`(그 망에 있는 클러스터 노드들의 주소와 MAC, `[{"address","macs":[…]}]` JSON — 화면이 보낸 그대로, MAC은 소문자), `last_run`·`last_ports_run`(주기 스캔·주기 포트 스캔이 마지막으로 **시작**한 때, RFC 3339 UTC, 없으면 `''`). 시작할 때 적으므로 실패한 스캔을 매분 다시 하지 않는다. 노드 로컬 — 주기는 그 노드의 설정이다.
- **ID 46** — `lan_devices.watch INTEGER NOT NULL DEFAULT 0`. 운영자가 "지켜보기"로 표시한 기기(0/1). 이름표와 함께 `PUT /network/devices/:mac`의 `watch`로 쓰며, 이름표처럼 저장된 `labelled_at`보다 이른 쓰기는 바꾸지 않는다. `lan_device_down` 알림 규칙이 이 기기들만 본다.
- **ID 47** — `lan_devices.missed INTEGER NOT NULL DEFAULT 0`. 그 기기의 망(`network`)을 성공적으로 스캔했는데 연속으로 찾지 못한 횟수. 스캔이 끝날 때 같은 트랜잭션에서, 그 망의 기기 중 찾은 것은 `0`으로, 못 찾은 것은 `+1`로 바꾼다. 다른 망의 기기와 이 노드가 본 적 없는(`network = ''`) 기기는 그대로. 지켜보는 기기의 값이 이 스캔으로 정확히 2가 되면 "안 보임", 2 이상이던 기기를 다시 찾으면 "다시 보임" 알림이 나간다. 응답에는 싣지 않는다.
- **ID 48** — `lan_conflict_notes` (이 노드가 알림 규칙에 이미 알린 주소 충돌, `internal/feature/lanscan/events.go`). `(network, ip, certain)` PK — `certain`은 1(확실: 클러스터 노드의 주소에 다른 MAC이 응답)·0(의심: `lan_claims`의 겹침)이라 한 주소의 두 종류는 다른 행이다. `last_at`은 스캔이 그 충돌을 마지막으로 본 때(RFC 3339 UTC). 망을 성공적으로 스캔할 때마다 같은 트랜잭션에서: 지금의 충돌 중 행이 없거나 `last_at`이 이번 스캔보다 24시간 넘게 앞선 것만 **새 소식**으로 알리고, 지금의 충돌은 모두 `last_at`을 이번 스캔으로 쓰고, 그 망의 행 중 `last_at`이 24시간보다 오래된 것은 지운다. 그래서 충돌은 처음 보일 때 한 번 알리고, 스캔마다 계속 보여도, 하루 안에 사라졌다 다시 보여도 다시 알리지 않으며, 하루 넘게 없다가 돌아오면 다시 알린다. 패널을 재시작해도 남는다. 다른 망의 행은 건드리지 않는다. 노드 로컬.
- **ID 49** — `lan_racks` (운영자가 그린 랙, `internal/feature/lanscan/racks.go`). `id TEXT PRIMARY KEY`(화면이 정한 랙 ID, 1~64자의 `A–Z a–z 0–9 _ -`), `doc TEXT NOT NULL`(`lanscan.RackDoc`의 JSON — `{"name","units","deleted","items":[{"id","u","height","kind","node"|"mac"|"text"}]}`, `PUT /network/racks/:id`가 검사하고 정리한 꼴: 문자열은 앞뒤 공백 없이, MAC은 소문자, 종류가 쓰지 않는 필드 없이), `updated_at TEXT NOT NULL`(화면이 쓴 때, RFC 3339, **보낸 그대로** — 시간대·소수 초가 섞이므로 글자가 아니라 시점으로 비교한다). 저장된 것보다 이른 `updated_at`의 쓰기는 아무것도 바꾸지 않는다. 지운 랙은 `{"name":"","units":n,"deleted":true,"items":[]}` 표시로 남아 그때 꺼져 있던 노드가 옛 랙을 되살리지 않게 하고, 표시의 `updated_at`이 노드 시계보다 30일 넘게 앞서면 그 뒤 랙을 바꾸는 쓰기가 같은 트랜잭션에서 지운다(쓰기의 `updated_at`이 아니라 노드 시계로 잰다). 지우지 않은 랙은 32개까지. 노드 로컬(FSM 복제 없음) — 화면이 한 랙을 같은 `updated_at`으로 여러 노드에 쓰고, 노드마다 가진 것과 받은 것 중 새 것을 남긴다.
- **ID 51** — `attention_items`, **ID 53** — `attention_muted` (확인할 것). 위의 해당 절 참조.
- **ID 52** — `alert_connection` (클러스터에 속하지 않은 패널의 알림 연결). 위의 "alert_connection" 참조.
- **ID 54** — `login_sessions` 테이블: 로그인 하나에 한 줄(`family_id`는 `refresh_tokens.family_id`와 같음), 기기의 User-Agent·주소·로그인 시각·마지막 사용 시각. `ended_at`이 있으면 목록에서 로그아웃한 것이고, 그 로그인에 발급된 액세스 토큰(`sid` 클레임)을 거절한다. 노드별이며 복제하지 않는다.

---

## ER 다이어그램 (텍스트)

```
┌─────────────────┐
│     admin        │
├─────────────────┤
│ id (PK, AUTO)   │
│ username (UQ)    │
│ password         │
│ totp_secret      │
│ created_at       │
└─────────────────┘

┌─────────────────┐
│    sessions      │
├─────────────────┤
│ id (PK, AUTO)   │
│ token_hash (UQ)  │
│ expires_at       │
└─────────────────┘

┌─────────────────────┐
│  compose_projects    │
├─────────────────────┤
│ id (PK, AUTO)       │
│ name (UQ)            │
│ yaml_path            │
│ status               │
│ created_at           │
└─────────────────────┘

┌─────────────────┐
│    settings      │
├─────────────────┤
│ key (PK)         │
│ value            │
└─────────────────┘

┌─────────────────────┐
│ custom_log_sources   │
├─────────────────────┤
│ id (PK, AUTO)       │
│ source_id (UQ)       │
│ name                 │
│ path                 │
│ created_at           │
└─────────────────────┘

┌─────────────────────┐
│  metrics_history     │
├─────────────────────┤
│ time (PK)            │
│ cpu (REAL)           │
│ mem_percent (REAL)   │
└─────────────────────┘

┌─────────────────────┐
│    audit_logs        │
├─────────────────────┤
│ id (PK, AUTO)       │
│ username             │
│ method               │
│ path                 │
│ status (INT)         │
│ ip                   │
│ node_id              │
│ created_at           │
└─────────────────────┘
  ↑ idx_audit_logs_created_at

┌─────────────────────┐
│  alert_channels      │
├─────────────────────┤
│ id (PK, AUTO)       │
│ type                 │
│ name                 │
│ config (JSON)        │
│ enabled (INT)        │
│ created_at           │
└─────────────────────┘

┌─────────────────────┐
│   alert_rules        │
├─────────────────────┤
│ id (PK, AUTO)       │
│ name                 │
│ type                 │
│ condition (JSON)     │
│ channel_ids (JSON)   │
│ severity             │
│ cooldown (INT)       │
│ node_scope           │
│ node_ids (JSON)      │
│ enabled (INT)        │
│ created_at           │
└─────────────────────┘

┌─────────────────────┐
│  alert_history       │
├─────────────────────┤
│ id (PK, AUTO)       │
│ rule_id (INT)        │
│ rule_name            │
│ type                 │
│ severity             │
│ message              │
│ node_id              │
│ sent_channels (JSON) │
│ created_at           │
└─────────────────────┘
  ↑ idx_alert_history_created_at
```

> 참고: 현재 테이블 간 외래 키(FK) 관계는 없음. 모든 테이블이 독립적으로 운영됨. `alert_history.rule_id`는 논리적으로 `alert_rules.id`를 참조하지만 FK 제약은 설정되어 있지 않음 (규칙 삭제 후에도 이력 보존).

---

## 데이터 보존 정책 요약

| 테이블 | 보존 | 정리 주기 | 구현 위치 |
|--------|------|----------|-----------|
| `audit_logs` | 최대 50,000행 | 5분 주기, 초과 시 오래된 10,000행 `DELETE` | `api/middleware/audit.go` |
| `metrics_history` | 24시간 (~1,440 포인트 @ 60초 간격) | 60초 주기, `time <= cutoff` `DELETE` | `internal/monitor/history.go` |
| `alert_history` | 제한 없음 | 수동 (UI에서 전체 삭제) | — |
| `task_jobs` | 최근 200개, 30일 이내 (`running`·`rebooting` 행은 제외) | 잡을 시작할 때와 부팅 때, 행과 로그 파일을 함께 `DELETE` | `internal/feature/taskjob/store.go` |
| `lan_devices` | 이름표 없는 기기는 마지막으로 본 뒤 14일, 이름표 있는 기기는 제한 없음 | LAN 스캔이 성공할 때마다 `DELETE` | `internal/feature/lanscan/registry.go` |
| `lan_claims` | 마지막으로 본 뒤 48시간 | LAN 스캔이 성공할 때마다 `DELETE` | `internal/feature/lanscan/registry.go` |
| `lan_conflict_notes` | 마지막으로 본 뒤 24시간 (그 망을 다음에 스캔할 때) | 그 망의 LAN 스캔이 성공할 때마다 `DELETE` | `internal/feature/lanscan/events.go` |
| `lan_racks` | 지우지 않은 랙은 제한 없음(32개까지), 지운 랙의 표시는 노드 시계로 30일이 지난 뒤의 쓰기까지 | 랙을 바꾸는 쓰기마다 `DELETE` | `internal/feature/lanscan/racks.go` |
| `login_sessions` | 갱신 토큰이 남아 있는 동안, 그 뒤 31일 | 1시간 주기 `DELETE` | `internal/feature/auth/refresh.go` |
| 그 외 모든 테이블 | 제한 없음 | 수동 (CRUD 엔드포인트 경유) | — |

## 백업/복구

**수동 백업/복구** — `POST /system/backup`이 `sfpanel.db` + `config.yaml` + 각 Compose 프로젝트 파일을 tar.gz로 스트리밍 다운로드하고, `POST /system/restore`가 업로드된 아카이브로 복원(WAL 체크포인트 후 교체).

**예약 백업** (v0.26.0~, 마이그레이션 33–34) — `backup_schedule` 테이블(단일 행 `id=1`)에 `enabled`/`interval_hours`/`retention`/`last_run`/`last_status`/`last_error`를 저장. `internal/feature/system/backup_schedule.go`의 백그라운드 러너(`StartBackupScheduler`, `cmd/sfpanel/main.go`에서 기동)가 `backupCheckInterval`(기본 10분)마다 깨어나 활성화·주기 도래 시 `<DB 디렉토리>/backups/`에 타임스탬프 tar.gz를 생성하고 `retention` 개수로 정리. 엔드포인트: `GET/PUT /system/backup/schedule`, `POST /system/backup/schedule/run`, `GET /system/backup/files/download`, `DELETE /system/backup/files`. 파일명은 `sfpanel-backup-YYYYMMDD-HHMMSS.tar.gz` 패턴으로 검증(다운로드/삭제 시 경로 traversal 차단).

수동 파일 복사 대안:
- **파일 복사 기반**: 서비스 정지 후 `sfpanel.db`, `sfpanel.db-shm`, `sfpanel.db-wal` 세 파일 함께 복사
- **온라인 백업**: `PRAGMA wal_checkpoint(RESTART)` 실행 후 `sfpanel.db` 단일 파일 복사 (프로세스 중단 없이 가능, 다만 `-wal` 파일에 부분 변경이 남아 있을 수 있음)

## 참고사항

- **WAL 모드**: 연결 시 DSN에서 `journal_mode(WAL)`을 지정하고, `Open()` 직후 `PRAGMA journal_mode;`로 실제 모드를 검증. `wal`이 아니면 명시적 `PRAGMA journal_mode=WAL`로 재설정 후 실패 시 에러 반환. 따라서 정상 시동된 프로세스는 항상 WAL 모드로 동작.
- **동시성**: `busy_timeout(5000)`으로 5초간 잠금 대기 + `SetMaxOpenConns(4)`. WAL 모드라 다수 reader가 단일 writer와 병행 가능하며, 잠긴 동안의 쓰기는 busy_timeout으로 직렬화.
- **AUTOINCREMENT vs ROWID**: 모든 id 컬럼에 `AUTOINCREMENT` 사용. SQLite에서 AUTOINCREMENT는 id 재사용을 방지하여 삭제된 행의 id가 재할당되지 않음을 보장.
- **시간대**: 모든 DATETIME 컬럼은 `CURRENT_TIMESTAMP` (UTC) 기준. 클라이언트에서 로컬 시간으로 변환.
- **비밀번호 보안**: `admin.password`는 bcrypt 해시로 저장 (`auth.HashPassword` 사용).
- **TOTP 시크릿**: `admin.totp_secret`은 **평문으로 저장됨** (TOTP 검증 시 복호화 필요). DB 파일 자체의 권한을 `0600` 이하로 유지할 것. `scripts/install.sh`는 `/etc/sfpanel/config.yaml`에는 `chmod 600`을 적용하지만 DB 파일 권한은 명시적으로 설정하지 않으므로 운영자가 주기적으로 확인 권장.
- **외래 키**: 스키마 간 FK 제약은 전혀 설정되어 있지 않음 (`foreign_keys(on)` 프래그마는 향후 대비). `alert_history.rule_id` 등은 논리적 참조만 존재.
