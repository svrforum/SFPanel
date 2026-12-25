# SFPanel 프론트엔드 스펙

> 라우트 표 확인: 2026-09-25 · 기준 버전: v0.78.0 (SPA 경로 45개 전부 수록)
>
> 페이지·컴포넌트·API 클라이언트 설명은 기능이 추가된 시점에 작성되어, 이후 하위 디렉토리로 분할된 구조나 최근 메서드가 빠져 있을 수 있습니다. 권한 있는 출처는 `web/src/`이며, 변경 요약은 `CHANGELOG.md`를 참조하세요. 본 문서가 코드와 어긋날 경우 코드를 우선시합니다.
>
> **부분 갱신: 2026-06-03 · v0.40.0** — v0.19.0~v0.40.0 개선 캠페인에서 추가/변경된 프론트엔드 표면(신규 공용 컴포넌트, 횡단 UI 패턴, 신규 페이지/플로우, API 클라이언트 메서드)을 반영했습니다. 변경 항목에는 `(v0.NN.0)` 표기를 달았습니다. 캠페인 이전 본문은 v0.9.0 기준이며, 일부 페이지(특히 Settings)는 그동안 구조가 바뀌어 해당 섹션에 갱신 노트를 덧붙였습니다.
>
> **부분 갱신: 2026-08-11 · v0.55.0** — v0.41.0~v0.55.0 변경 반영: 설정 4-탭 재편(v0.41), 앱스토어 언인스톨·딥링크(v0.42), 스택 마이그레이션 UI(v0.46+), 클러스터 Docker 스택 뷰(v0.47–v0.48), Monaco 슬림화(v0.49), 다크모드·터미널 하드닝·키보드 접근성(v0.53), PWA 매니페스트 단일화(v0.54), 의존성 실측 버전(v0.55). 신규 표기는 동일하게 `(v0.NN.0)`. 의존성 버전은 package-lock 해석(설치) 버전 기준.

## 개요

- **프레임워크**: React 19 + TypeScript + Vite 8 (rolldown 기반)
- **스타일**: Tailwind CSS v4 + shadcn/ui (일부 컴포넌트) + Toss 디자인 시스템 영향 (컬러, 라운딩, 그림자)
- **다크모드**: `web/src/lib/theme.ts` — light/dark/system 3-상태, localStorage `sfpanel-theme`, `<html>`에 `.dark` 클래스 토글, `index.html` 인라인 pre-paint 스크립트로 플래시 방지, system 모드는 OS 변경 라이브 추종 (v0.53.0)
- **모바일 셸**: BottomNav + MoreMenu — md 미만에서 사이드바 대신 하단 네비게이션. 상단 헤더는 없고, 클러스터 모드의 서버 고르기는 화면 위 범위 줄(`ScopeBar`)의 서버 버튼과 MoreMenu 서랍 위쪽의 서버 버튼이 맡는다(범위 줄이 없는 터미널에서는 세션 헤더의 서버 칩)
- **상태 관리**: React hooks (useState, useEffect, useCallback, useRef, useMemo)
- **라우팅**: React Router v7 (BrowserRouter)
- **국제화**: react-i18next + i18next-browser-languagedetector (한국어/영어)
- **토스트 알림**: Sonner (via shadcn/ui 래퍼)
- **코드 에디터**: Monaco Editor (@monaco-editor/react)
- **터미널**: xterm.js (@xterm/xterm + fit/web-links/search 애드온)
- **차트**: uPlot v1.6 (시계열 차트)
- **캔버스**: React Flow (`@xyflow/react` 12, MIT) — 실행 현황의 캔버스 보기에만. 자체 지연 청크라 캔버스를 고르기 전에는 받지 않는다
- **아이콘**: Lucide React
- **QR 코드**: qrcode.react (`QRCodeSVG`) — Settings 보안 탭 2FA QR + WireGuard 피어 클라이언트 config QR
- **엔트리포인트**: `web/src/main.tsx` -> `<App />`
- **CSS**: `web/src/index.css` (Tailwind 설정)
- **코드 분할**: `React.lazy()` + `<Suspense>`로 모든 페이지를 lazy loading

---

## 라우팅

`App.tsx`에서 정의. `SetupGuard`가 최상위에서 초기 셋업 여부를 체크하고, `ProtectedRoute`가 JWT 토큰 기반 인증을 검증한다. 모든 페이지 컴포넌트는 `React.lazy()`로 동적 임포트되며, `<Suspense fallback={<PageLoader />}>`로 감싸져 코드 분할을 구현한다.

| 경로 | 컴포넌트 | 인증 필요 | 레이아웃 | 설명 |
|------|----------|-----------|----------|------|
| `/connect` | Connect | X | 없음 (독립) | Tauri 데스크톱 서버 접속 (URL 입력, health check, 진단, 언어 선택) |
| `/login` | Login | X | 없음 (독립) | 관리자 로그인 |
| `/setup` | Setup | X | 없음 (독립) | 초기 관리자 계정 생성 (첫 실행 시) |
| `/` | - | O | Layout | `/dashboard`로 리다이렉트 |
| `/dashboard` | Dashboard | O | Section | 시스템 대시보드 (실시간 메트릭). 단일 서버에서는 대시보드 메뉴 항목의 `요약` 탭(탭 줄 `요약 · 실행 중인 항목`). 클러스터에는 실행 현황이 따로 있어 탭 줄이 없다 |
| `/running` | Running | O | Section | 단일 서버에서는 대시보드의 `실행 중인 항목` 탭(레지스트리 `standaloneOnly`), 클러스터에서는 탭 줄 없이 이 이름이 제목이다(탭 제목은 두 모드 모두 이 이름). 실행 현황 — 노드 범위: 서버 고르기가 고른 서버(주소의 `?node=`, 클러스터가 아니면 이 서버)에서 돌고 있는 스택·독립 컨테이너·게시 포트와 확인할 것. 아래 "Running (실행 현황)" |
| `/appstore` | AppStore | O | Docker | 앱스토어 (원클릭 Docker 앱 설치). Docker 메뉴 항목의 마지막 탭 — 주소는 `/docker` 밖 그대로(아래 `/docker` 행) |
| `/appstore/:appId` | AppStore | O | Docker | 앱 상세 딥링크 (URL로 상세 모달 직접 오픈, 뒤로가기 지원) (v0.42.0) |
| `/appstore` (모달) | AppStoreDetailModal | O | AppStore 내장 | 앱 상세 + 설치 모달 (SSE 설치 진행률) |
<<<<<<< HEAD
| `/cluster` | Cluster | O | Layout | 클러스터 관리 (탭 줄 + Outlet 구조, 인덱스는 `nodes`로 `replace`). 탭 줄(`서버 목록 · 키 교체`)은 클러스터 메뉴 항목의 화면(`/cluster/nodes`·`/cluster/security`)에서만, 그리고 셸이 클러스터 모드라고 믿을 때(`LayoutOutletContext.clusterEnabled === true`)만 보인다. 이 라우트 아래의 실행 현황(`/cluster/running`)과 그룹 작업(`/cluster/tasks/*`)은 `모든 서버`의 별도 메뉴 항목이라(`navOwner`) 클러스터의 제목도 탭 줄도 없다 — 그룹 작업은 메뉴 이름(`그룹 작업`)을 제목(h1)으로 두고, 실행 현황은 자기 제목을 그린다. 단일 서버(이번 로드의 `/cluster/status`가 `enabled: false`라고 답했을 때 — 확실한 답만)에서는 `/cluster/overview`(만들기·가입 폼) 밖의 `/cluster/*`를 `replace`로 `/cluster/overview`로, `/cluster/running`만 `/running`으로 보낸다. 상태 답이 늦거나 실패한 클러스터 노드는 연 화면과 탭을 그대로 둔다(저장된 모드로 탭 줄이 보임). 떠나기·해제가 받아들여진 뒤의 상태(재시작 카드와 읽고 닫을 때까지 남는 경고 대화상자)는 이 이동보다 위에서 `Cluster`가 갖고, 열린 화면에는 outlet 컨텍스트(`cluster/outlet.ts`: 제목 옆 자리 `headSlot`과 `exited()`)로 건넨다 |
| `/cluster/overview` | ClusterStart | O | Cluster | 클러스터가 없는 서버의 화면: 만들기·가입 폼(`ClusterInitForm`), 또는 구성원인데 클러스터가 시작되지 않았다는 안내(`configured`). 상태를 읽지 못하면 폼 대신 이유와 [다시 시도] — 읽지 못한 것을 "클러스터 없음"으로 보고 이미 클러스터에 있는 서버에 만들기를 권하던 결함. 클러스터에 있으면 `/cluster/nodes`로 `replace` |
| `/cluster/running` | Running (`scope="cluster"`) | O | Cluster | 실행 현황 — 데이터센터 범위: 모든 노드를 노드마다 한 구역으로. `모든 서버`의 메뉴 항목(클러스터만)이라 클러스터 탭 줄이 없고, 탭 제목은 클러스터가 아니라 "실행 현황" |
| `/cluster/nodes` | ClusterNodes | O | Cluster | 서버 목록 — 클러스터의 화면이다(예전 개요는 없다). 서버마다 한 줄이고 이름이 그 서버의 대시보드를 연다. 폰은 두 줄(이름 / 종류·버전·주소, 응답이 없으면 붉은 `응답 없음 · 마지막 응답 …`이 앞에), 데스크톱은 이름(아래에 그룹·라벨)·종류·상태·버전·주소·메뉴 여섯 칸. 순서는 매니저, 에이전트, 각각 이름순(리더를 앞에 두지 않는다 — 업데이트마다 줄이 자리를 바꾼다). 검색과 필터는 서버가 11대 이상이거나 주소가 필터를 가져왔을 때만. **자료**(`useClusterList`·`clusterList.ts`): `/ws/cluster/overview`가 5초마다 밀어 주는 목록, 12초 동안 없으면 15초마다 `GET /cluster/overview`. `stale`인데 리더가 없으면 그 매니저의 사본으로 줄은 그리되 상태는 `알 수 없음`, 행 메뉴는 이 서버의 떠나기만, 위에 필요한 매니저 수를 말한다(투표하는 매니저의 과반). `stale`인데 리더가 있으면 마지막으로 받은 목록을 둔다. 읽기가 실패하면 목록은 남고 노란 줄에 이유와 [다시 시도]. **제목 옆**: [서버 추가](서버가 한 대뿐일 때만 채운 버튼)와 ⋯ `클러스터 작업`(`ClusterMenu`: 패널 업데이트…, 이름 변경…(지금 이름), 클러스터 해제… — 리더가 없으면 해제만, 해제는 이름을 쳐야 한다). **행 메뉴**(`NodeRowMenu`): 그룹·라벨 편집, 매니저의 주소 편집(`api.updateClusterNodeAddress`), 이 서버를 리더로, 에이전트로 전환/매니저로 승격, 서버 제거 — 접속 중인 서버의 줄에는 제거 대신 **클러스터 떠나기**(`api.leaveCluster(force?)`, 강제는 409 `CLUSTER_QUORUM`일 때만). 매니저 둘 중 하나를 제거하면 서버가 409 `CLUSTER_QUORUM`으로 답하고 화면이 한 번 더 물은 뒤 `force=true`로 보낸다; 제거한 매니저가 갖고 있던 비밀을 교체하라는 줄은 닫을 때까지 남는다. **패널 업데이트**: 뒤처진 서버(응답하는 서버만 — `nodesBehind`)가 있으면 목록 위 한 줄에 [업데이트], 대화상자에서 고르는 것은 에이전트를 한 번에 몇 대씩 할지 하나(`ClusterUpdateDialog`), 진행 중에는 `…(으)로 업데이트 중 · N대 남음`과 각 줄의 버전 자리에 그 서버의 단계(`updateProgress.ts`의 `rowStep`), 실패와 멈춘 이유는 서버의 코드를 화면 언어로(`updateWords.ts`, 코드가 없는 예전 리더는 그 문장 그대로). 진행은 화면이 아니라 `updateRun.ts`가 갖고, 다른 화면에서는 `ClusterUpdateChip`이 말한다. 스트림이 끝맺음 없이 끊기면(이 매니저도 재시작한다) 끝났다고 하지 않고 리더의 `updating`을 따른다. 맨 아래 `최근 기록 N`은 접혀 있다. **서버 추가** 버튼(`components/AddAgentDialog.tsx`, `?add=agent`로도 열림): 첫 단계에서 `SSH로 설치`(→ 에이전트 설치 창 `/cluster/tasks/builtin%2Fagent-install`, 토큰을 만들지 않음)와 `가입 명령 복사(토큰)` 중 고르고(열리면 포커스는 대화상자 자신에 있다 — Radix는 링크를 건너뛰고 토큰 쪽 버튼에 포커스를 줘, Enter 한 번이 하루짜리 토큰을 만들었다), 토큰 쪽을 고를 때마다 에이전트 토큰(`api.createClusterToken(undefined, 'agent')`, 서버 기본 24시간)을 만들고 `sfpanel agent join` / `install.sh --agent` 두 줄(`agentJoinCommands`, sudo 없이·이름 선택, 이름은 `NODE_NAME_PATTERN`)과 남은 시간을 보인다. 토큰 직후의 노드 ID 집합과 3초마다 받는 목록을 비교(`detectJoined`)해 새 에이전트가 보이면 완료 화면 + [서버 열기]. 응답에 `kind`가 없으면(예전 리더 = 매니저 토큰) 명령 대신 업데이트 안내, 그 토큰은 만드는 체인 안에서 한 번만 폐기(`id` = 토큰 앞쪽 절반의 첫 16진 12자리; 예전 리더는 모르는 id에 401로 답해 로그아웃시키므로 다시 부르지 않는다)하고 폐기했는지 알린다. 에이전트 토큰은 닫아도 폐기하지 않는다. "대신 매니저 추가" 접힘 절에 매니저 토큰 만들기(`ManagerTokenSection`, `joinCommands`)와 대기 토큰 목록·폐기(`PendingTokens`, 종류 열; 폐기 404 = 이미 쓰였거나 만료, 목록만 다시 받음). 행 메뉴의 **에이전트로 전환**(온라인 매니저, 리더는 비활성 + 안내; `ConvertNodeDialog` — 지워지는 것·남는 것, 이 브라우저가 붙은 매니저면 다른 매니저 주소, 노드 이름 입력)과 **매니저로 승격**(온라인 에이전트; `PromoteNodeDialog` — 받는 비밀, Raft 포트). 202 뒤 `RoleChangeProgress`가 3초마다 목록만 다시 받아(503 등 실패는 무시) `roleChangePhase`로 판정: 전환은 온라인 에이전트, 승격은 투표자면 끝. 승격된 매니저가 2분 넘게 비투표자면 Raft 포트 안내, 3분 안에 끝나지 않으면 시간 초과 안내. 전환 중 목록에서 잠시 빠진 노드는 자리 행으로 남는다. 전환이 끝나면 비밀 교체(`/cluster/security`)로 가는 카드. 거부(`CLUSTER_CONVERT_REFUSED`·`CLUSTER_PROMOTE_REFUSED`)는 대화상자 안에 제목 + 서버 이유, 502 `INTERNAL_ERROR`는 목록을 보라는 안내 |
=======
| `/cluster` | Cluster | O | Section | 클러스터 관리 (인덱스는 `overview`로 `replace`). `Cluster`(`pages/Cluster.tsx`)는 아래의 단일 서버 이동만 맡고 `<Outlet>`을 넘긴다. 머리는 다른 화면처럼 `Section`이 그린다: 탭 줄 `개요 · 서버 목록`은 셸이 클러스터 모드라고 믿을 때만(서버 목록·키 교체는 레지스트리에서 `clusterOnly`), 키 교체는 탭이 아니라 서버 목록의 ⋯에서 연다. 이 라우트 아래의 실행 현황(`/cluster/running`)과 그룹 작업(`/cluster/tasks/*`)은 `모든 서버`의 별도 메뉴 항목이라(`navOwner`) 자기 이름이 제목이고 탭 줄이 없다. 단일 서버(이번 로드의 `/cluster/status`가 `enabled: false`라고 답했을 때 — 확실한 답만)에서는 `/cluster/overview`(만들기·가입 폼) 밖의 `/cluster/*`를 `replace`로 `/cluster/overview`로, `/cluster/running`만 `/running`으로 보낸다. 상태 답이 늦거나 실패한 클러스터 노드는 연 화면을 그대로 둔다(저장된 모드로 탭 줄이 보임) |
| `/cluster/overview` | ClusterOverview | O | Cluster | 클러스터 개요 + 초기화 + **disband(TypeToConfirm, v0.30.0)**. **(v0.31.0)** 마운트 시 1회 fetch 후 `/ws/cluster/overview` WebSocket으로 status+overview+recent events 통합 스냅샷 수신(기존 15s 3회 폴링 대체, follower는 `stale` 플래그+배너). **(v0.22.0)** 클러스터 업데이트 뷰는 **per-node 스테퍼 + 전체 진행률 바**(완료/전체, 실패 수; 구조화 SSE 기반 — `api.clusterUpdateStream`). 매니저·에이전트 온라인/전체 카드(에이전트 0이면 숨김), 오프라인 에이전트 띠(stale이 아닐 때, `/cluster/nodes?kind=agent&status=offline`), 기준 버전(리더가 캐시한 `latest_version`과 노드가 실제로 돌리는 가장 높은 버전 중 더 새로운 쪽 — 리더의 캐시는 한 시간마다, 리더일 때만 갱신된다)보다 낮은 온라인 노드 수, 롤링 업데이트의 물결 크기 입력. 노드 상태 목록은 lg(1024px) 미만에서 지표 막대를 이름 아래 줄로 내린다 — 한 줄이면 행이 700px 안팎이라 카드가 지표와 수정·탈퇴 버튼을 잘랐다. 진행은 `updateProgress.ts`의 `reduceUpdateEvents`로 대상 버전·현재 물결·멈춘 이유를 보이고, 리더가 재시작하면 리더에 붙은 화면이 돌아오기를 기다린다. 탈퇴의 강제 확인은 409 `CLUSTER_QUORUM`일 때만, 탈퇴·해체의 `warnings`는 읽고 닫을 때까지 남는 대화상자(노드가 단독으로 돌아와 화면이 초기화 폼으로 바뀌어도 남고, 닫은 뒤에야 재시작을 기다린다) |
| `/cluster/running` | Running (`scope="cluster"`) | O | Cluster | 실행 현황 — 데이터센터 범위: 모든 노드를 노드마다 한 구역으로. `모든 서버`의 메뉴 항목(클러스터만)이라 클러스터 탭 줄이 없고, 탭 제목은 클러스터가 아니라 "실행 현황" |
| `/cluster/nodes` | ClusterNodes | O | Cluster | 노드 목록 + 제거/리더 이전/그룹·라벨 편집. 머리에 [에이전트 추가], ⋯에 키 교체(`/cluster/security`). 목록은 스스로 다시 읽고, 못 읽으면 두고 있는 목록 위에 `StaleListNote`. **(v0.19.0)** 노드 **advertised 주소 인라인 편집**(`api.updateClusterNodeAddress`) + 로컬 노드 행에서 **클러스터 떠나기**(quorum-loss force 오버라이드, `api.leaveCluster(force?)`). **에이전트 추가** 버튼(`components/AddAgentDialog.tsx`, `?add=agent`로도 열림): 첫 단계에서 `SSH로 설치`(→ 에이전트 설치 창 `/cluster/tasks/builtin%2Fagent-install`, 토큰을 만들지 않음)와 `가입 명령 복사(토큰)` 중 고르고(열리면 포커스는 대화상자 자신에 있다 — Radix는 링크를 건너뛰고 토큰 쪽 버튼에 포커스를 줘, Enter 한 번이 하루짜리 토큰을 만들었다), 토큰 쪽을 고를 때마다 에이전트 토큰(`api.createClusterToken(undefined, 'agent')`, 서버 기본 24시간)을 만들고 `sfpanel agent join` / `install.sh --agent` 두 줄(`agentJoinCommands`, sudo 없이·이름 선택, 이름은 `NODE_NAME_PATTERN`)과 남은 시간을 보인다. 토큰 직후의 노드 ID 집합과 3초마다 받는 목록을 비교(`detectJoined`)해 새 에이전트가 보이면 완료 화면 + [서버 열기]. 응답에 `kind`가 없으면(예전 리더 = 매니저 토큰) 명령 대신 업데이트 안내, 그 토큰은 만드는 체인 안에서 한 번만 폐기(`id` = 토큰 앞쪽 절반의 첫 16진 12자리; 예전 리더는 모르는 id에 401로 답해 로그아웃시키므로 다시 부르지 않는다)하고 폐기했는지 알린다. 에이전트 토큰은 닫아도 폐기하지 않는다. "대신 매니저 추가" 접힘 절에 매니저 토큰 만들기(`ManagerTokenSection`, `joinCommands`)와 대기 토큰 목록·폐기(`PendingTokens`, 종류 열; 폐기 404 = 이미 쓰였거나 만료, 목록만 다시 받음). 행 메뉴의 **에이전트로 전환**(온라인 매니저, 리더는 비활성 + 안내; `ConvertNodeDialog` — 지워지는 것·남는 것, 이 브라우저가 붙은 매니저면 다른 매니저 주소, 노드 이름 입력)과 **매니저로 승격**(온라인 에이전트; `PromoteNodeDialog` — 받는 비밀, Raft 포트). 202 뒤 `RoleChangeProgress`가 3초마다 목록만 다시 받아(503 등 실패는 무시) `roleChangePhase`로 판정: 전환은 온라인 에이전트, 승격은 투표자면 끝. 승격된 매니저가 2분 넘게 비투표자면 Raft 포트 안내, 3분 안에 끝나지 않으면 시간 초과 안내. 전환 중 목록에서 잠시 빠진 노드는 자리 행으로 남는다. 전환이 끝나면 비밀 교체(`/cluster/security`)로 가는 카드. 거부(`CLUSTER_CONVERT_REFUSED`·`CLUSTER_PROMOTE_REFUSED`)는 대화상자 안에 제목 + 서버 이유, 502 `INTERNAL_ERROR`는 목록을 보라는 안내 |
>>>>>>> feat/simplify
| `/cluster/stacks` | `<Navigate>` | O | Layout | 예전 클러스터 Docker 화면의 주소. 모든 노드의 스택은 실행 현황이 보이므로 `/cluster/running`으로 `replace` 이동한다(단일 서버면 거기서 다시 `/running`). `/cluster` 라우트 밖에 두어, 상태 답이 먼저 와도 `Cluster`의 단일 서버 리다이렉트가 이 주소를 `/cluster/overview`로 보내지 않는다 |
| `/cluster/stacks/:node/:name` | `LegacyClusterStack` (`App.tsx`) | O | Layout | 예전 클러스터 스택 상세의 주소. `/docker/stacks/:name?node=:node`로 `replace` 이동한다 — 서버는 주소로만 고르고(셸이 고르고 알린다), 떠날 때 되돌리지 않는다 |
| `/cluster/security` | ClusterSecurity | O | Cluster | 키 교체 — 클러스터 비밀 교체(①-2). 서버 목록의 ⋯에서 열리고, 제목 앞의 ←(`서버 목록으로`)로 돌아간다(레지스트리의 `back` — 탭 줄에 없고 제목은 자기 이름이다). 카드 넷 — JWT 키·내부 프록시 비밀·에이전트 키·클러스터 CA — 이 `api.getClusterRotation()`을 5초마다(`useVisibleInterval`) 받아 세대·단계·기다리는 노드(`waitingLine`이 서버가 쓰는 이유 — offline·not heard from·버전·단계 시작 뒤 응답 없음·다음 비밀/CA 상태 — 를 화면 언어로 옮기고, 모르는 줄은 그대로)·노드별 표(온라인, 세대/새 키/믿는 CA·인증서 CA, 교체 지원 여부)를 보인다(`RotationCard`, 휴대폰은 카드). JWT는 위험 확인 뒤 200이면 이 세션도 끝났으므로 `api.clearToken()` → `/login`. 프록시·에이전트 키는 확인 뒤 202, 이어지는 폴링이 단계를 보인다. CA는 클러스터 이름 입력(`TypeToConfirmDialog`) + 단계 기한 선택(15m/30m/1h/2h)으로 시작하고 `CARotationStepper`가 trust → reissue → promote → done(되돌아가면 rollback → drop → aborted와 이유)을 그린다. trust·reissue에서만 기한·카운트다운과 [멈추고 현재 CA 유지]. `CLUSTER_ROTATION_REFUSED`·`UPDATE_IN_PROGRESS`는 카드(CA는 대화상자) 안에 제목 + 이유, 거부된 멈춤은 "교체를 멈추지 못했습니다" 제목. CA 되돌림 이유(`reason`)와 업데이트 멈춤 이유는 서버 코드가 없어 서버 문장 그대로. 폴링 실패(503 리더 확인 실패 등)는 마지막 상태를 두고 경고 줄. 판정은 `lib/clusterRotation.ts` |
| `/cluster/tasks` | ClusterTasks | O | Cluster | 그룹 작업 — `모든 서버`의 메뉴 항목(클러스터만). 제목(h1)은 메뉴 이름 `그룹 작업`이고 탭 줄은 없다. 고른 것이 없으면 md 이상에서는 오른쪽 칸이 실행 기록을 보인다. 왼쪽 작업 목록(`api.listTasks`)은 내장 / 내 작업 / Git(저장소별) 세 갈래 + 화면 언어의 이름·설명으로 거르는 검색 + 새 작업 + 맨 아래 "실행 기록". 내장 작업의 이름·설명·입력 라벨·단계 이름은 서버의 한국어 대신 ID로 `cluster.tasks.builtins.<key>.*`를 쓴다(`taskBuiltins.ts`). 진행 중인 실행이 있으면 목록 위에 "실행 중 n건" 띠와 각 실행으로 가는 링크(`api.listTaskRuns`를 10초마다, `useVisibleInterval`). 휴대폰은 목록이 위쪽 선택기(고른 것의 이름 + 펼침)가 된다. 단일 서버에서는 이 경로들이 모두 `/cluster/overview`(만들기·가입 폼)로 `replace` 이동한다(위의 `/cluster` 행). 아래 경로가 모두 이 한 페이지이고 URL이 오른쪽 칸을 고른다 |
| `/cluster/tasks/:taskId` | ClusterTasks | O | Cluster | 고른 작업의 실행 설정. 내장 ID는 슬래시를 한 번 이스케이프한다(`/cluster/tasks/builtin%2Fcommand`); 새로 고쳐도 같은 작업이 선택된다. `?nodes=<id,id>`가 있으면 그 서버들만 대상으로(작업의 그룹·종류 대상은 비움), `input.<name>=<값>`은 작업이 가진 입력만 채운다(`lib/taskPrefill.ts`). 읽은 값은 주소에서 replace로 지우고(`withoutInputs` — 명령에 비밀번호가 있을 수 있는데, 주소는 방문 기록과 그 동기화에 남고 새로 고칠 때 패널의 요청 로그에 간다) 그 기록 항목의 state(`runInputs`)에 두어, 새로 고침·뒤로 가기에서 다시 채운다. `nodes`와 다른 질의값은 주소에 남는다. 입력 칸은 한 줄이고, `builtin/command`의 명령과 주소가 준 값에 줄바꿈이 있는 칸은 줄을 지키는 여러 줄 상자다(한 줄 칸은 줄을 붙여 보이고, 고치면 붙은 채 보낸다). 다른 화면의 `여러 서버에서 업데이트…`(패키지 업데이트 카드)·`여러 서버에 설치…`(패키지 검색 행)·`여러 서버에서 재시작…`(서비스 행 메뉴)·`여러 서버에서 실행`(터미널 셸 스니펫)이 이 주소를 지금 서버 하나를 `nodes`로 해 연다(`useFleetRunHref` — 서버가 둘 이상인 클러스터에서만, 노드 목록이나 지금 서버의 id가 오기 전에는 없다). 모니터링 에이전트 화면의 [Zabbix 배포]·[Wazuh 배포]는 고른 서버들을, [… 연결값 다시 적용 (N대)]는 그 에이전트가 패키지로 설치된 서버 전부를 `nodes`로 해 `builtin/zabbix-agent`·`builtin/wazuh-agent`를 연다. `agent` 단계가 있는 작업의 미리 보기는 그 에이전트를 건드리지 않는 노드를 실패가 아니라 흐린 색의 "<에이전트> 건너뜀 — <이유>"(`SERVER_AGENT_SKIPPED`의 `details.why`: OS·옛 Zabbix 에이전트·패키지 밖 설치·패키지 없음·정한 버전보다 새것 — `details`가 주면 OS 이름(`os`)과 설치된 버전·정한 버전(`installed`·`version`)을 넣고, 없으면 뺀 문장, 모르는 이유는 노드의 문장. `agentSkipWhy`)로 말하고, 실행 화면의 단계 출력 창도 그렇게 건너뛴 단계(와 Proxmox 호스트의 재부팅)를 같은 문장으로 말한다(실행 기록 단계의 `code`·`details` — `stepSummaryText`; 그것이 없는 이전 실행과 그 밖의 단계는 노드의 `summary` 그대로), 그 단계를 모르는 버전의 노드는 빠지는 이유 "이 작업의 단계를 모르는 버전 — 업데이트하세요"(`step_unsupported`)로 말한다. 그 에이전트의 연결값이 저장되지 않았으면 미리 보기가 `400 SERVER_AGENT_NOT_CONFIGURED`("<에이전트> 연결값을 먼저 모니터링 에이전트 화면에서 저장하세요")로 거부된다. **`builtin/agent-install`**(`AGENT_INSTALL_TASK_ID`)이면 실행 설정 대신 **에이전트 설치 창**(`tasks/install/AgentInstallSetup.tsx`, `data-testid="task-pane-install"`)을 그린다 — 목록이 오기 전에도 그리고, 작업 라우트(조회·미리 보기·실행)를 부르지 않으며 복제·편집·삭제가 없다. 서버 표(IP 또는 호스트·SSH 포트·이름(비우면 서버의 hostname)·그룹, 휴대폰은 서버마다 카드)와 [줄마다 붙여넣기](`parseServerLines`, 빠진 줄은 "N번째 줄: …"로), [Tailscale에서 고르기](`install/TailnetPickDialog.tsx`: 누른 순간 `api.agentInstallTailnet()` — `GET /cluster/agent-installs/tailnet` — 을 한 번 부르고, 리더 tailnet의 Linux 기기를 줄마다 체크 상자·이름·IP·온라인/오프라인·`ssh`면 "Tailscale SSH" 배지로 보인다. `node`가 있는 기기("이미 클러스터에 있음")와 오프라인 기기는 고를 수 없고, 9대부터 이름·IP 찾기 칸. `on_tailscale: false`면 `reason`(`not_installed`·`not_running`·`no_address`)과 함께 리더가 Tailscale에 있는 매니저여야 하니 서버 목록에서 리더십을 이전하라고, 기기가 없으면 Linux 기기가 없다고, 거부·실패(`500 AGENT_INSTALL_TAILNET_FAILED` 포함)는 `taskErrorMessage` 문장으로. [N대 추가]는 행마다 host = `ip`, 이름은 폼 검사가 받는 기기 이름(아니면 비움)으로 넣고, 표에 이미 있는 IP는 건너뛰며, 빈 행은 붙여넣기처럼 없앤다(빈 행 하나뿐인 표는 고른 기기로 바뀐다). 직접 입력한 계정이면 추가한 기기가 모두 `ssh`일 때 인증을 Tailscale SSH로 바꾸고 한 줄로 알리며, 일부만 `ssh`면 없는 기기를 이름으로 말하고 인증은 그대로 둔다 — 저장된 로그인을 골랐으면 계정은 방식까지 고른 그대로이고, 그 로그인이 Tailscale SSH면 일부만 `ssh`일 때 없는 기기를 같은 한 줄로 말한다(비밀번호·개인 키 로그인이면 아무 말도 없다). 판정은 `install/installTailnet.ts`), 계정 하나(사용자 + 비밀번호 / 개인 키(파일에서 읽기 64 KiB까지, 암호문) / Tailscale SSH 라디오, sudo 비밀번호는 비밀번호 방식에서 "접속 비밀번호와 같음"이 기본, `root`면 sudo 칸 없음 — 칸은 `install/AccountFields.tsx`로, 저장된 로그인의 수정과 같다), 계정 위의 **저장된 로그인** 선택(판정은 `install/installLogins.ts`): 창이 열릴 때 `api.agentInstallLogins()`(`GET /cluster/agent-installs/logins`)를 한 번 읽어 "직접 입력"과 로그인마다 "이름 (사용자 · 방식)"을 보인다. 처음 고른 값은 마지막 설치가 쓰거나 저장한 로그인이 목록에 있으면 그것(그 `id`만 `localStorage`의 `sfpanel_install_login`에 둔다 — 비밀은 두지 않는다), 없으면 목록의 첫 로그인, 저장된 것이 없으면 직접 입력이다. 다만 목록이 오기 전에 계정을 입력했거나 Tailscale에서 고른 기기가 인증을 바꿨으면, 늦게 온 목록이 그 계정을 저장된 로그인으로 바꾸지 않고 직접 입력 그대로 둔다. 목록을 읽지 못하면 그 이유 한 줄(`taskErrorMessage`)과 함께 직접 입력만 남는다(선택도 저장도 없음). 저장된 로그인을 고르면 계정 칸 대신 사용자 · 방식 · sudo(접속 비밀번호를 씀 / 저장됨 / 없음 / root라 필요 없음) 한 줄만 보이고, 시작 본문의 계정은 `{ login: id }` 하나뿐이다(`buildInstallRequest`의 세 번째 인자 — 다른 계정 키는 없다). 리더가 시작을 받으면 그 `id`를 기억하고, `404 AGENT_INSTALL_LOGIN_NOT_FOUND`면 고른 로그인이 지워졌으니 다시 고르라고 말하며 목록을 다시 읽어 같은 규칙으로 고른다. 직접 입력에서 **이 로그인 정보 저장**을 켜면 이름 칸이 나오고(앞뒤 공백을 리더의 `strings.TrimSpace`처럼 뺀 1~64자, 제어 문자 없음, 목록의 다른 로그인과 대소문자 무시하고 겹치지 않음 — 리더와 같은 검사에 "이미 있음"을 더함), [미리 보기]·[설치 시작]은 먼저 `api.createAgentInstallLogin`(`loginBody`: 이름과 시작과 같은 계정, 빈 비밀은 보내지 않음)으로 저장하고, 저장된 로그인을 목록에 넣고 저장 상자를 끈 뒤(다시 시작해도 또 저장하지 않는다) 입력한 계정 그대로 시작한다 — 저장된 로그인으로 시작하면 리더가 그 실행의 서버를 사설망·tailnet으로 제한하지만, 이 계정은 운영자가 이 서버들에 쓰려고 입력한 것이다. 직접 입력과 입력한 비밀은 그대로 두고, 리더가 시작을 받으면 저장한 로그인의 `id`를 기억해 다음에 창을 열면 그 로그인이 골라져 있다. 저장 뒤 시작이 거부되면 다른 거부처럼 직접 입력과 비밀이 칸에 남고, 그다음에 받은 시작이 그 `id`를 기억한다. 저장이 거부되면 시작하지 않고 비밀은 칸에 남는다: `409 AGENT_INSTALL_LOGIN_EXISTS`와 이름을 말하는 `400 AGENT_INSTALL_INVALID`는 이름 칸 아래(저장된 로그인을 고르거나 저장 상자를 끄면 이름 칸과 함께 사라진다), 그 밖(`409 AGENT_INSTALL_LOGIN_LIMIT`, 64 KiB를 넘은 본문의 코드 없는 `413` — 다른 작업 요청의 1 MiB가 아닌 로그인의 한도로 말한다 — 포함)은 폼의 오류로. 저장된 로그인이 하나라도 있으면 선택 옆 **관리**가 `install/InstallLoginsDialog.tsx`를 연다: 로그인마다 이름(단어 사이에서 줄바꿈)·사용자 · 방식·마지막 수정 시각과 [수정]·[삭제]. [수정]은 이름·사용자·방식·그 방식의 비밀·sudo를 바꿔 `api.updateAgentInstallLogin`(PUT)으로 보낸다. 비밀 칸은 늘 빈 채로 열리고 비워 두면 보내지 않으며(리더가 저장된 것을 그대로 씀), 그렇다는 안내는 뷰의 `has_*`가 저장돼 있다고 할 때만 보인다 — 암호문은 저장된 키를 그대로 둘 때만(새 키는 넣은 암호문 또는 없음), 저장된 sudo 비밀번호는 비워도 지워지지 않으니 없애려면 로그인을 지우고 다시 저장하라고. 거부는 그 칸 아래에(이름이 지워졌으면 목록에서 빼고 대화상자에 문장으로, 이 칸들에 없는 필드의 `AGENT_INSTALL_INVALID`는 요청이 거부됐으니 새로 고치라는 문장으로). [삭제]는 앱의 확인 대화상자를 거쳐 DELETE. 바뀐 목록을 창의 선택이 따라가며, 고른 로그인이 지워지면 위의 규칙으로 다시 고른다 — 그 밖에는 고른 로그인이나 직접 입력이 그대로다. 대화상자는 제목과 버튼을 화면에 둔 채 목록이나 수정 칸만 그 안에서 스크롤한다(휴대폰에서 키보드가 올라와도). 저장된 로그인을 고르거나 저장을 켜면 자물쇠 문구가 "저장된 로그인은 클러스터의 매니저가 보관하고, 비밀번호는 사설망이나 리더의 tailnet 서버에만 보낸다"로 바뀐다. 설치 방법(자동·온라인·오프라인)과 동시 대수(1~5, 기본 3), [미리 보기](`review: true`)와 [설치 시작]. 본문은 늘 `buildInstallRequest`로 만들고 `api.startAgentInstall`의 202 뒤 `/cluster/tasks/runs/<run_id>`로 간다. 보내기 전 문제는 `formProblems`로 행·칸 옆에, 리더의 `400 AGENT_INSTALL_INVALID`는 `problemFromError`가 `details.row`·`field`를 보낸 표에 맞춰 그 행·칸 옆에 둔다. 입력한 비밀(비밀번호·키·암호문·sudo 비밀번호)은 컴포넌트 상태에만 있고 요청의 본문으로만 나간다 — 시작의 본문, 또는 저장을 켰을 때 저장된 로그인의 POST·PUT 본문: `type=password` + 보이기 토글, `autoComplete="off"`, 키 칸은 `spellCheck={false}`, `<form>`이 없어 주소·저장소·초안에 남지 않고, 창을 떠나면 상태와 함께 사라진다. 저장된 로그인의 비밀은 브라우저로 돌아오지 않는다(있는지만 안다). 리더가 거부한 시작(어떤 오류 답이든)과 리더에 닿지 못한 시작은 비밀을 칸에 그대로 두어, 원인만 고쳐 다시 넣지 않고 시작한다. 리더가 받은 시작(202)은 비밀을 지운 뒤 실행 화면으로 간다. 판정·본문은 `install/installForm.ts` |
| `/cluster/tasks/new`, `/cluster/tasks/:taskId/edit` | ClusterTasks | O | Cluster | 작업 편집기(지연 로딩) — 단계 카드(`TaskStepCard`)와 YAML 두 보기. 단계 종류는 명령·패키지·서비스·파일·스택·재부팅·**모니터링 에이전트 배포**(`agent` — 내장 "에이전트 설치 (SSH)"가 설치하는 SFPanel 에이전트와 다른 것): 이 카드의 칸은 Zabbix/Wazuh를 고르는 선택 하나이고, 그 아래 연결값은 모니터링 에이전트 화면에서 정한다는 `/agents` 링크가 선택의 설명(`aria-describedby`)이다 — 연결값과 서버 이름은 문서에 쓰지 않고 리더가 노드마다 채운다. 편집 중인 초안은 그 링크로 다녀와도 남는다(`taskDrafts`) |
| `/cluster/tasks/runs` | ClusterTasks | O | Cluster | 실행 기록. 정적 마디라 `:taskId`보다 먼저 맞는다 |
| `/cluster/tasks/runs/:runId` | ClusterTasks | O | Cluster | 한 실행의 진행 화면과 기록 상세. 지금 클러스터에 있는 노드의 행에는 `이 서버 터미널`(`/terminal?node=<id>`)과 `이 서버 열기`(`/dashboard?node=<id>`) — 데스크톱은 이름 옆 아이콘(제목 + 접근 이름 `<동작>: <이름>`), 휴대폰은 카드의 글자 링크 — 가 있고, 셸이 보여 주는 서버와 상관없이 그 행의 서버로 간다. 클러스터를 떠난 노드의 행과 에이전트 설치 실행의 행(설치하는 서버이지 노드가 아니다)에는 없다(`TaskRunView`의 `serverLinks` → `TaskRunMatrix`). **에이전트 설치**(`run.kind === 'agent-install'`, `isInstallRun`)는 같은 스트림·표를 쓰되 행이 서버(이름 → 호스트 → 행 키)이고 열이 고정된 다섯 국면(`cluster.tasks.builtins.agentInstall.steps.0`~`4`: 접속·사전 점검·설치·등록·연결 확인), 칸은 그 국면의 로그(`TaskNodeOutput`, 리더가 답함)를 연다. 머리는 `InstallRunHead`(서버 수·동시 대수, 저장된 로그인으로 시작했으면 시작한 사람 옆에 "저장된 로그인"과 그 이름(`run.inputs.login`), 중지만 — 강제 중지·다시 실행 없음). 표 위의 `InstallBanners`가 행의 `awaiting`을 묻는다: 호스트 키 지문 전체와 [맞음, 계속]·[아니요, 중단](보여 준 지문을 그대로 보냄) — 지문 아래에 행의 `host_key_tailscale`이 `match`면 Tailscale이 알려 주는 키와 같다고(성공 색), `mismatch`면 다르니 서버에서 키를 확인하기 전에는 승인하지 말라고(경고 색) 한 줄, 없거나 모르는 값이면 아무것도 보이지 않는다(보여 주기만 하고 승인은 운영자의 몫), Tailscale 확인 주소(`safeCheckURL` — `https:`만 링크, 호스트를 옆에 글자로, 그 밖은 글자로만; 다른 질문은 실행 중인 행에만 묻지만 확인은 행 상태와 상관없이 묻는다 — 되돌리기의 정리가 실패한 행에서 다시 접속할 때도 확인을 요구할 수 있다), 단독 패널 전환 확인(돌고 있는 단독 패널과 예전 SFPanel이 남긴 데이터를 함께 말하고, 둘 다 에이전트가 이어받아 로컬 계정이 사라진다고), 검토(`installReview`): 검토를 요청한 설치(`inputs.review`)는 모든 서버가 검토를 기다리거나 끝났을 때(기다리는 서버가 하나 이상)에만 그 서버들을 한 띠에 모은 [설치 계속]을 내고, 그 전에는 같은 띠에 사전 점검을 통과한 서버 수와 전체 수를 보이며 모든 서버가 준비되면 검토가 열린다고 말한다(리더는 답한 그때 기다리던 서버만 계속하므로). 중지 확인은 아직 등록되지 않은 서버는 멈추고 정리하며 이미 에이전트로 등록된 서버는 되돌릴 때까지 클러스터에 남는다고 말한다. 표 아래 `InstallRowActions`는 이유를 `reason_details`로 문장화하고(`installReasonText`) 등록된 채 실패한 서버에 [다시 확인]·[되돌리기](위험 확인), 등록된 뒤 중지된 서버(`stopped`, `AGENT_INSTALL_STOPPED`)에 [되돌리기]만(다시 확인 없음; 되돌린 뒤 `AGENT_INSTALL_CREDENTIALS_GONE {reverted: removed}`가 되면 정리 명령), 등록된 서버에 [서버 열기](성공했지만 그룹 라벨을 못 붙인 `AGENT_INSTALL_LABEL_FAILED {group}`는 그 그룹을 서버 목록에서 붙이라는 경고와 [서버 열기]만), 인증 정보를 지울 때까지 남은 시간(`credentials_until`, 1초마다), 손으로 정리해야 할 서버(`needsCleanup`)에는 정리 명령(`cleanupCommand` — 그 버전 태그(릴리스가 아니면 `main`)의 `install.sh uninstall --purge`와, 설치 도중 리더를 잃은 서버에 남는 임시 디렉터리 `/tmp/sfpanel-agent.*` 지우기)을 보인다. 설치 전부터 SFPanel이 있던 서버(`sfpanel_before`)에는 정리 명령을 어떤 경우에도 보이지 않고(`needsCleanup`이 거짓), 실패하거나 중지되면 아무것도 지우지 않았다고 말하며(`keptPanelNote`), `reason_details.panel`이 `restarted`면 패널을 다시 시작했다고, `restart_failed`거나 설치 단계가 시작된 뒤 리더가 바뀌어 등록되지 않았으면 패널이 멈춰 있으면 시작하라며 `sudo systemctl start sfpanel`을 명령으로 보인다. 그런 서버의 되돌리기 확인은 노드만 제거한다고 말한다. 리더에 Tailscale 주소가 없어 Tailscale 주소의 서버에 닿지 못하거나(`AGENT_INSTALL_UNREACHABLE`) 가입시킬 주소가 없으면(`AGENT_INSTALL_CLUSTER_NOT_READY` `gate: join_address`) `tailscale: leader_none`일 때 서버 목록에서 Tailscale에 있는 매니저(`managers`)로 리더십을 이전하라고, 그런 매니저가 없으면 매니저 하나를 tailnet에 넣으라고 말한다. 리더 변경(`AGENT_INSTALL_LEADER_CHANGED`)은 서버가 어디까지 갔는지로 말한다: 설치 단계(`steps[2]`)가 대기·건너뜀이면 아무것도 설치하지 않았으니 새로 설치하라고, 시작했고 `node_id`·`sfpanel_before`가 없으면 서버 목록에서 그 IP의 에이전트를 제거하고 아래 정리 명령으로 서버를 정리하라고, 시작했고 `node_id` 없이 `sfpanel_before`면 그 IP의 에이전트를 제거하라고(정리 명령 없이, 위의 패널 시작 안내와 함께), `node_id`가 있으면(어디까지 갔든) 서버 목록에서 확인하라고. 저장된 로그인이 비밀번호를 보내야 하는데 행의 주소가 사설망도 리더의 tailnet도 아니어서 접속 전에 멈춘 행(`AGENT_INSTALL_LOGIN_OFF_NETWORK`)은 행의 IP(`address`, 없으면 "서버"·"the server")를 넣어 말한다: 저장된 로그인의 비밀번호는 그런 서버에만 보내니 이 서버는 계정을 직접 입력해 설치하라고, Tailscale 주소인데 리더의 tailnet에 그 IP의 기기가 없으면(`tailnet: not_listed`) 주소를 확인하거나 계정을 직접 입력하라고, 리더가 tailnet을 확인하지 못했으면(`tailnet: unknown` — Tailscale이 꺼져 있거나 응답하지 않음) 그 IP에 보내지 않았으니 Tailscale이 켜진 매니저로 리더를 옮긴 뒤 다시 설치하라고. 승인 뒤 호스트 키가 바뀐 행(`AGENT_INSTALL_HOST_KEY_CHANGED`)은 지금 서버가 보이는 키(`host_key`)와 승인한 키(`approved`)를 둘 다 줄이지 않고 보이고, 승인한 종류의 키가 없으면(`host_key` 없음) 승인한 키만 보인다. 답이 거부되면 그 띠·행 안에 문장으로 두고 다시 보내지 않는다. [다시 확인]·[되돌리기]가 `404 AGENT_INSTALL_NOT_FOUND`면 이 설치를 진행한 세션이 사라졌다고(리더가 바뀌었거나 다른 설치가 시작됨) 서버 목록에서 그 서버를 제거하고 서버는 손으로 정리하라는 문장을 보인다(`rowActionErrorText`; `sfpanel_before`면 서버는 그대로 두라고). 판정은 `install/installRun.ts` |
<<<<<<< HEAD
| `/cluster/tokens` | — | O | Cluster | 토큰 페이지는 서버 추가 대화상자로 흡수되었다. 예전 주소는 `/cluster/nodes?add=agent`로 이동해 대화상자를 연다(`App.tsx`의 `Navigate`) |
| `/agents` | Agents | O | Layout | 모니터링 에이전트 — `모든 서버`의 메뉴 항목(클러스터만, 그룹 작업 다음). 클러스터의 Zabbix·Wazuh 연결값과 모든 서버의 두 에이전트(설치·설정 파일의 값·실제 연결). 주소에 `?node=`를 달지 않는다. 단일 서버(이번 로드의 `/cluster/status`가 `enabled: false`라고 답했을 때)는 `/cluster/overview`로 `replace` 이동한다. 아래 "Agents (모니터링 에이전트)" |
| `/map` | MapPage → MapDevices (인덱스) | O | Layout | 구성도 — `모든 서버`의 메뉴 항목(두 모드 모두)이고 탭 줄은 `기기 · 랙`. `MapPage`(`pages/Map.tsx`)가 머리·탭 줄과 서버 읽기를 맡고, 탭은 `<Outlet context>`(`MapContext`)로 서버들을 받는다. 클러스터에서는 모든 온라인 서버를 하나로 읽어 주소에 `?node=`를 달지 않는다. 아래 "Map (구성도)" |
=======
| `/cluster/tokens` | — | O | Cluster | 토큰 페이지는 에이전트 추가 대화상자로 흡수되었다. 예전 주소는 `/cluster/nodes?add=agent`로 이동해 대화상자를 연다(`App.tsx`의 `Navigate`) |
| `/agents` | Agents | O | Section | 모니터링 에이전트 — `모든 서버`의 메뉴 항목(클러스터만, 그룹 작업 다음). 클러스터의 Zabbix·Wazuh 연결값과 모든 서버의 두 에이전트(설치·설정 파일의 값·실제 연결). 주소에 `?node=`를 달지 않는다. 단일 서버(이번 로드의 `/cluster/status`가 `enabled: false`라고 답했을 때)는 `/cluster/overview`로 `replace` 이동한다. 아래 "Agents (모니터링 에이전트)" |
| `/map` | MapPage → MapDevices (인덱스) | O | Section | 구성도 — `모든 서버`의 메뉴 항목(두 모드 모두)이고 탭 줄은 `기기 · 랙`. `MapPage`(`pages/Map.tsx`)가 서버 읽기와 ⋯의 새로고침을 맡고(제목·탭 줄은 `Section`), 탭은 `<Outlet context>`(`MapContext`)로 서버들을 받는다. 클러스터에서는 모든 온라인 서버를 하나로 읽어 주소에 `?node=`를 달지 않는다. 아래 "Map (구성도)" |
>>>>>>> feat/simplify
| `/map/rack` | MapRack | O | MapPage | 구성도의 `랙` 탭 |
| `/docker` | `<Navigate>` (인덱스) | O | Docker | `/docker/stacks`로 `replace` 이동. `Docker`(`pages/Docker.tsx`)는 `Section` 안의 경로 없는 레이아웃 라우트로 `/docker/*`와 `/appstore`·`/appstore/:appId`를 함께 감싸고, ⋯의 전체 정리와 Docker 설치 카드, 출력 창, Outlet을 그린다. 탭 줄은 `스택 · 컨테이너 · 리소스 ▾(이미지 · 볼륨 · 네트워크) · 앱스토어` |
| `/docker/stacks` | DockerStacks | O | Docker | Docker Compose 스택 목록 (기본 서브라우트) |
| `/docker/stacks/:name` | DockerStacks | O | Docker | 스택 상세 (서비스 목록, YAML 편집, 로그, 셸) |
| `/docker/containers` | DockerContainers | O | Docker | 컨테이너 관리 |
| `/docker/images` | DockerImages | O | Docker | 이미지 관리 |
| `/docker/volumes` | DockerVolumes | O | Docker | 볼륨 관리 |
| `/docker/networks` | DockerNetworks | O | Docker | 네트워크 관리 |
| `/files` | Files | O | Section | 파일 관리자 |
| `/cron` | CronJobs | O | Section | 예약 작업(root 크론탭) 관리. 시스템 메뉴 항목의 탭 |
| `/logs` | Logs | O | Section | 시스템 로그 뷰어. `?source=<id>`가 그 소스를 연다 |
| `/processes` | Processes | O | Section | 프로세스 관리자. 시스템 메뉴 항목의 탭 |
| `/services` | Services | O | Section | Systemd 서비스 관리. 시스템 메뉴 항목의 첫 탭(메뉴의 시스템이 여기로 간다). 제목은 `시스템`, 탭 줄은 `서비스 · 프로세스 · 예약 작업 · 패키지 · 성능 튜닝`이고 탭마다 브라우저 탭 제목이 그 탭의 이름이다 |
| `/network` | `<Navigate>` (인덱스) | O | Section | `/network/interfaces`로 `replace` 이동. 네트워크/VPN의 탭 줄은 `인터페이스 · VPN ▾(WireGuard · Tailscale)` |
| `/network/interfaces` | NetworkInterfaces | O | Section | 네트워크 인터페이스 관리 (기본 서브라우트) |
| `/network/wireguard` | NetworkWireGuard | O | Section | WireGuard VPN 클라이언트 관리 |
| `/network/tailscale` | NetworkTailscale | O | Section | Tailscale VPN 클라이언트 관리 |
| `/disk` | `<Navigate>` (인덱스) | O | Section | `/disk/overview`로 `replace` 이동. 탭 줄은 아래 "Disk" |
| `/disk/overview` | DiskOverview | O | Section | 디스크 개요 + S.M.A.R.T. + I/O 통계 (기본 서브라우트) |
| `/disk/usage` | DiskUsage | O | Section | 디스크 사용량 탐색기 (경로/깊이별 분석) |
| `/disk/partitions` | DiskPartitions | O | Section | 파티션 관리 |
| `/disk/filesystems` | DiskFilesystems | O | Section | 파일시스템 관리 |
| `/disk/lvm` | DiskLVM | O | Section | LVM PV/VG/LV 관리 |
| `/disk/raid` | DiskRAID | O | Section | RAID 배열 관리 |
| `/disk/swap` | DiskSwap | O | Section | 스왑 관리. Swappiness 카드가 성능 튜닝(`/tuning`)으로 링크 |
| `/disk/network-shares` | DiskNetworkShares | O | Section | 네트워크 드라이브(SMB/CIFS·NFS) 등록·마운트 (v0.63.0+) |
| `/firewall` | `<Navigate>` (인덱스) | O | Section | `/firewall/rules`로 `replace` 이동 |
| `/firewall/rules` | FirewallRules | O | Section | UFW 규칙 관리 (기본 서브라우트) |
| `/firewall/ports` | FirewallPorts | O | Section | 열린 포트 — 포트 맵 표(UFW+Docker+프로세스+주소), 줄마다 규칙 추가 |
| `/firewall/portmap` | (redirect) | O | Section | `/firewall/ports`로 리다이렉트 (열린 포트와 포트 맵이 표 하나로 합쳐짐, 예전 북마크용) |
| `/firewall/fail2ban` | FirewallFail2ban | O | Section | Fail2ban jail 관리 |
| `/firewall/docker` | FirewallDocker | O | Section | Docker 방화벽 (DOCKER-USER 체인) |
| `/firewall/logs` | (redirect) | O | Section | `/logs?source=firewall`로 리다이렉트 (방화벽 › 로그 탭은 로그 화면으로 흡수, 예전 북마크용) |
| `/packages` | Packages | O | Section | 시스템 패키지 관리 + Docker 설치. 시스템 메뉴 항목의 탭 |
| `/tuning` | Tuning | O | Section | 성능 튜닝 — 커널 sysctl 최적화(범주별 적용, 롤백). 시스템 메뉴 항목의 다섯째 탭. 아래 "Tuning (`/tuning`, 시스템 탭)" |
| `/terminal` | Terminal | O | Layout | 터미널 — tmux 세션(셸·Claude·Codex·Gemini) 레일 + 큰 패널, tmux가 없으면 PTY 폴백. `?dir=<절대 경로>`가 있으면 그 폴더로 새 세션 창을 한 번 열고 주소에서 `dir`을 replace로 지운다(파일 관리·Docker 스택의 `여기서 터미널 열기`). 바꾸는 것은 작업 디렉터리뿐이고 기억된 계정·도구(`sfpanel_ai_last:<node>`)는 그대로다. tmux가 없으면(PTY 폴백) 폴더는 버리고 `폴더를 열려면 tmux가 있어야 합니다`를 한 번 알린다. 상대 경로, 4096자를 넘는 값, 제어 문자가 든 값은 쓰지 않지만(`dirParam`) 주소에서는 똑같이 지운다. |
| `/ai` | (redirect) | O | Layout | `/terminal`로 리다이렉트 (v0.76.0 이전 북마크·Android 앱용) |
<<<<<<< HEAD
| `/settings` | Settings | O | Layout | 계정/시스템 설정 |
| `/settings` (내장) | AlertSettings | O | Settings 내장 | 알림 받을 곳(모든 서버 공통)과 직접 만든 규칙(서버마다) |
=======
| `/settings` | Settings | O | Section | 계정/시스템 설정 |
| `/settings` (내장) | AlertSettings | O | Settings 내장 | 알림 채널/규칙 관리 (Discord, Telegram) |
>>>>>>> feat/simplify

### 화면의 머리 (`Section`)

`/terminal`과 없는 주소, 리다이렉트를 뺀 모든 화면은 경로 없는 라우트 `<Route element={<Section />}>`(`components/Section.tsx`) 안에 있다. `Section`은 `pageHead(pathname, clusterEnabled)`(`lib/navigation.ts`)가 레지스트리에서 읽은 제목·탭·뒤로 가기로 `PageHeader`를 그리고 `<Outlet>`에 셸의 outlet context를 그대로 넘긴다. 화면은 제목도 탭 줄도 적지 않으므로 모든 화면의 첫 내용이 같은 자리에서 시작한다 — 폰에서 제목 줄 44px, 탭 줄 48px(`e2e/tests/page-fit.spec.ts`).

- **화면이 할 수 있는 것**은 `<PageActions main={…} menu={…} />`로 넘긴다. 제목 줄 끝에 포털로 그려진다: 주된 행동 하나(`main`)와 나머지를 담은 ⋯(`menu` — `DropdownMenuItem`·`DropdownMenuSeparator`, 이름 `common.moreActions` `다른 동작`). 한 화면에 `PageActions`는 하나다.
- **탭**은 메뉴 항목의 탭(`navTabs`) 중 지금 모드에 있는 것(`clusterOnly`·`standaloneOnly`)이고, 하나뿐이면 탭 줄이 없다. 드문 탭은 레지스트리의 `fold`가 이름 붙은 메뉴로 모은다: 디스크의 `구성`(`setup`), 네트워크의 `VPN`(`vpn`), Docker의 `리소스`(`resources`).
- **탭 줄에 없는 화면**(레지스트리의 `back`, 지금은 키 교체)은 자기 이름이 제목이고 앞에 ←가 있다. 셸도 이것을 다른 화면으로 센다(`viewKey` — 스크롤·포커스가 새로 시작한다).
- 탭마다 있던 두 번째 제목은 화면 낭독기만 읽는 `<h2>`이고, 화면을 설명하는 부제는 없다.

### 라우트 가드

- **TauriGuard**: Tauri 데스크톱 환경에서만 활성화. 서버 URL이 설정되지 않은 경우 `/connect` 페이지로 리다이렉트. 웹 브라우저 환경에서는 패스스루.
- **SetupGuard**: 모든 라우트를 감싸고, `/setup` 경로가 아닌 경우 `api.getSetupStatus()`를 호출하여 `setup_required === true`이면 `/setup`으로 리다이렉트. **모듈 레벨 `setupChecked` 변수**로 결과를 캐싱하여 한 번 체크 후에는 재호출하지 않음.
- **ProtectedRoute**: 토큰이 이미 있으면 그대로 통과. 없으면 `api.bootstrapSession()`으로 **페이지 로드당 한 번** 조용히 갱신을 시도하고(그동안 `PageLoader` 스피너), 성공하면 요청한 페이지를, 실패하면 `/login`을 보여준다. 액세스 토큰은 sessionStorage에 있어 탭을 닫으면 사라지지만 서버가 심은 7일짜리 httpOnly 리프레시 쿠키(`sfpanel_refresh`, 경로 `/api/v1/auth`)는 남아 있다 — 그 쿠키는 JS로 읽을 수 없으므로 세션이 살아 있는지 알 방법은 `POST /auth/refresh`를 한 번 물어보는 것뿐이다. 묻지 않고 바로 리다이렉트하던 것이 브라우저를 다시 열 때마다 로그인을 다시 하게 만든 원인이다(이슈 #54).

### 코드 분할 (Code Splitting)

모든 페이지 컴포넌트는 `React.lazy()`로 동적 임포트:

```tsx
const Login = lazy(() => import('@/pages/Login'))
const Dashboard = lazy(() => import('@/pages/Dashboard'))
const DockerStacks = lazy(() => import('@/pages/docker/DockerStacks'))
// ... 모든 페이지 동일 패턴
```

`<Suspense>`는 전체 `<Routes>`를 감싸며, 로딩 중에는 `PageLoader` 컴포넌트 (스피너 애니메이션)를 표시.

---

## 페이지 컴포넌트

### Connect (Tauri 전용)
- **파일**: `web/src/pages/Connect.tsx`
- **기능**: Tauri 데스크톱 클라이언트에서 서버 접속 페이지. 서버 URL 입력, health check API 호출로 연결 가능 여부 확인, 연결 실패 시 진단 기능 (포트/방화벽/DNS 등), 언어 선택 (한국어/영어). 웹 브라우저에서는 접근 불가 (TauriGuard가 리다이렉트).
- **사용 API**: `api.healthCheck()`
- **사용 컴포넌트**: Button, Input (shadcn/ui)
- **상태**: serverUrl, connectionStatus, diagnostics, language

### Login
- **파일**: `web/src/pages/Login.tsx`
- **기능**: 관리자 로그인 폼. 사용자명/비밀번호 입력 후 JWT 토큰 수령. 서버에서 2FA 요구 시 TOTP 코드 입력 필드가 동적으로 표시됨. **(v0.34.0)** 2FA 화면에서 "복구 코드로 로그인" 토글 시 TOTP 필드가 복구 코드 필드로 교체되고, 유효한 코드는 사용 시 소진됨.
- **사용 API**: `api.login(username, password, totpCode?, recoveryCode?)`
- **사용 컴포넌트**: Button, Input, Label (shadcn/ui)
- **상태**: username, password, totpCode, showTotp, useRecovery, recoveryCode, error, loading

### Setup
- **파일**: `web/src/pages/Setup.tsx`
- **기능**: 첫 실행 시 관리자 계정 생성 위저드. 사용자명(기본값 "admin"), 비밀번호, 비밀번호 확인 입력. **(v0.54.0)** 비밀번호는 최소 **12자** + 공용 비밀번호 denylist 거부(서버 검증). 첫 설정 요청은 서버가 loopback/사설망(RFC1918) 소스로 제한하며, 공용 IP에서는 SSH 터널 안내 에러를 반환.
- **사용 API**: `api.setupAdmin(username, password)`
- **사용 컴포넌트**: Button, Input, Label (shadcn/ui)
- **상태**: username, password, confirmPassword, error, loading

### Dashboard
- **파일**: `web/src/pages/Dashboard.tsx` (~600줄)
- **기능**: 노드 단위 시스템 현황 대시보드 (클러스터 Layout 내에서 선택 노드 범위로 렌더)
<<<<<<< HEAD
  - 제목(`<h1>`): 클러스터 모드에서는 서버 목록에 있는 서버 이름(Layout의 `serverName`)이고, 호스트명이 그와 다르면 바로 아래 "호스트명 · <hostname>" 한 줄. 단일 서버이거나 노드 목록을 아직(또는 못) 받았으면 호스트명
  - 호스트 정보 (hostname, OS, platform+version, kernel, uptime, CPU 코어, **주 IP**)
  - **확인할 것** (있을 때만, 맨 위): 보고 있는 서버의 `GET /system/attention` 답을 홈과 같은 `ProblemList`로(`useServerAttention`, 30초). 대시보드가 스스로 판정하지 않는다. 줄은 그 일을 보는 화면으로 가고(`lib/attention.ts`의 `problemPath`, 클러스터에서는 `?node=`), 옆의 단추로 치워 두면 알림에서 되돌릴 수 있다(`useDismissLines`). 서버가 읽지 못한 원천은 "확인하지 못한 것"으로 다시 시도 단추와 함께, 이 라우트가 없는 옛 서버는 업데이트하라는 말과 링크로 말한다. 그 밖에 갱신하지 못한 영역은 수만 세고, 각 영역이 자기 오류를 보인다. 치워 둔 컨테이너(`dismissed`)는 Docker 카드의 수에서도 빠진다
=======
  - 맨 위 한 줄: 실시간 수신 상태, **주 IP**, 가동 시간, 갱신 시각. 서버 이름은 셸(메뉴 위·화면 위 한 줄)만 말하고 여기서 되풀이하지 않는다
  - 호스트 정보 (hostname, OS, platform+version, kernel, uptime, CPU 코어)
  - **확인 필요** (문제가 있을 때만, 맨 위): 확인이 필요한 컨테이너 → `/docker/containers`, 80% 이상 찬 디스크(가장 찬 실제 파일시스템) → 무엇이 채우는지 보이는 그 디스크의 사용량 탭 `/disk/usage?path=<마운트 지점>`, 마지막 백업 실패 → `/settings?tab=system`, 이상 있는 RAID 배열(한 줄, 배열 이름들 — en `RAID array needs attention · …`) → RAID 탭 `/disk/raid`. 이 줄들과 아래 백업·업데이트 링크는 `useServerScope().href()`로 만들어, 클러스터에서는 보고 있는 서버의 `?node=`를 단다(새 탭에서도 같은 서버). RAID 판정은 `web/src/lib/raid.ts`(순수 함수, `raid.test.ts`): `mdadm --detail`의 상태는 `clean, degraded`처럼 쉼표로 이어지므로 낱말마다 읽는다. `raidNeedsAttention`은 `degraded`·`failed`·`inactive`이거나 실패한 구성원(`failed > 0`)이 있는 배열이고, 재동기화만 하는 `clean, resyncing`은 아니다. RAID 탭의 상태 색도 같은 `raidTone`을 쓴다. mdadm이 없는 서버(`TOOL_NOT_INSTALLED`)는 배열이 없는 것으로 보고, 그 밖의 읽기 실패만 "N개 항목을 갱신하지 못했습니다"에 센다. 자원 카드의 디스크는 그대로 `/disk/filesystems`
>>>>>>> feat/simplify
  - 실시간 메트릭 카드 4개 (CPU / 메모리+Swap / 디스크 / 네트워크)
  - CPU/메모리 히스토리 차트 (**1/4/12/24h** 범위 토글)
  - Docker 컨테이너 요약 (실행/중지/전체 카운트 + 최근 컨테이너 목록, "전체 보기" → /docker)
  - 네트워크 I/O 실시간 송수신 속도 및 누적량
  - Top 프로세스 테이블 (CPU 사용률 상위, 10초마다 갱신)
  - 최근 로그 — **syslog / 방화벽 탭 토글** (각 8 / 50줄; "전체 보기"는 보고 있는 탭의 소스로 로그 화면을 연다: `/logs?source=syslog|firewall`)
  - **업데이트 배너** (`update_info` 기반) → `/settings?tab=system`
  - 빠른 실행 바로가기 5개 (파일, Docker, 패키지, 크론, 로그)
- **사용 API**: `api.getDashboardOverview()` (host+metrics+history+version+update_info **통합**), `api.getNetworkInterfaces()`, `api.getTopProcesses()`, `api.getContainers()`, `api.readLog('syslog', 8)`, `api.readLog('firewall', 50)`
- **WebSocket**: `useWebSocket({ url: '/ws/metrics' })` — 실시간 메트릭(2초), 클러스터 래핑(노드 타겟 가능)
- **사용 컴포넌트**: MetricsCard, MetricsChart, Table (shadcn/ui)
- **변경 이력**: 기존 `getSystemInfo()`+`getMetricsHistory()` 2회 호출 → `getDashboardOverview()` 단일 호출로 통합(초기 로드 요청 수 감소). 호스트 정보에 IP, 로그 패널에 방화벽 탭, 상단 업데이트 배너 추가.

### Running (실행 현황)
- **파일**: `web/src/pages/Running.tsx` + `web/src/pages/running/**` (구역·타일·확인 필요·호스트 포트·데이터 훅, 캔버스는 `running/canvas/**`), 판정은 `web/src/lib/running.ts`, 캔버스 배치는 `web/src/lib/runningLayout.ts`(둘 다 순수 함수, `*.test.ts`)
- **기능**: 지금 돌고 있는 것을 한 화면에 — 무엇이 문제인지가 맨 위. 보고 이동하는 곳이라 시작·중지 같은 동작은 없다.
  - 맨 위의 `StaleListNote`: 노드 목록을 다시 읽지 못해 앞서 읽은 보드를 두고 있을 때만 그렇다고 말하고 [다시 시도]를 준다. 첫 읽기의 실패는 본문이 한 번만 말한다. 화면을 떠난 뒤 도착한 노드 목록으로는 어느 노드에도 묻지 않는다
  - 합계: 노드 온라인 n/m(데이터센터 범위만), 스택, 실행 중인 컨테이너, 확인 필요. 불러오지 못한 노드는 합계에서 빼고 "서버 N대는 불러오지 못해 합계에서 뺐습니다"라고 말한다
  - **확인 필요 N** (N > 0일 때만): 순서는 응답 없는 노드 → 재시작 반복·비정상(상태 검사 실패)·dead 컨테이너 → 일부만 실행 중인 스택(실행 중이 아닌 컨테이너 가운데 코드 0으로 끝나지도, 누가 멈추지도 않은 것이 있을 때만 — `stackInPart`; 한 번 돌고 코드 0으로 끝난 작업만 남은 스택은 "일부 실행 2/3"이라고 적되 경고색도 줄도 없다) → 0이 아닌 코드로 종료했거나(누가 멈춘 것은 빼고 — 행의 `stop_requested`) 시작하지 못한(행의 `start_failed` — "시작 실패"라고 적고, Docker가 함께 주는 지난번 종료 시각은 적지 않는다) 컨테이너. 같은 순위는 노드 순서, 이름 순. 스택은 컨테이너 문제를 모아 한 줄이고(가장 나쁜 순위), 컨테이너 하나가 전부인 줄은 그 로그(`/docker/containers?container=<id>&tab=logs`)로, 나머지는 스택으로 간다. 아무것도 돌지 않고 실패도 없는 스택은 일부러 내린 것으로 보고 줄을 만들지 않는다. 비정상 종료는 얼마나 오래됐든 센다 — 대시보드·컨테이너 목록과 같은 공용 `containerNeedsAttention`
  - 노드 구역(데이터센터 범위): 이름(접기 버튼, 접힘은 `localStorage` `sfpanel-running-folded`), 종류·역할(`KindBadge`), 상태(`NodeStatus`)와 응답이 없으면 마지막 응답, CPU·메모리·디스크(`/cluster/overview`의 metrics). 노드 범위는 구역 머리 없이 한 카드
  - **스택 N**: 패널이 관리하는 스택은 컨테이너가 없어도 타일이 있고, 그 컨테이너는 **compose가 돌았던 디렉터리**(`com.docker.compose.project.working_dir` 라벨이 스택의 `path`이거나 그 아래)로 맞춘다 — 패널은 프로젝트 이름을 주지 않고 compose를 돌리므로 `com.docker.compose.project` 라벨은 파일의 `name:`, `.env`의 `COMPOSE_PROJECT_NAME`, 점이 빠진 디렉터리 이름일 수 있고, 라벨로 맞추면 돌고 있는 스택이 "중지됨"으로 보였다(스택 화면의 `ListProjectsWithStatus`와 같은 방식). 디렉터리로 하나도 못 찾은 스택만 라벨 이름(대소문자 무시)으로 맞춘다. 그 밖에 라벨로만 보이는 프로젝트도 타일이 된다(관리 스택과 이름이 같으면 관리 스택 다음에). 상태 말 실행 중(n=m) / 일부 실행(0<n<m) / 중지됨(n=0) + n/m, 서비스 이름(컨테이너 이름에서 프로젝트 접두사와 복제 번호를 뺀 것, 같은 이름은 한 번 — 가장 나쁜 컨테이너의 말로), 실행 중이 아닌 서비스는 말(재시작 중, "1시간 전 종료 (코드 1)" 등)과 함께
  - **독립 컨테이너 N**: 라벨 없는 컨테이너. 실행 중이면 이미지, 종료했으면 언제·코드
  - **포트 칩**: 게시된 포트(`PublicPort > 0`)만, 포트+프로토콜마다 하나(0.0.0.0과 ::는 하나). 127.0.0.1·::1에만 묶이면 "내부", 링크 아님. TCP만 링크 — 새 탭(`target="_blank" rel="noopener noreferrer"`, 이름에 "새 탭에서 열림"). 판정은 게시 포트와 컨테이너 포트(`PrivatePort`)를 **둘 다** 본다: 둘 중 하나가 443·8443이면 `https`(`4443:443`), 둘 중 하나가 아래 목록이면 링크 아님(`5433:5432`). 호스트는 모든 주소(0.0.0.0·::)에 묶인 포트면 이 브라우저가 붙은 노드는 브라우저가 쓰는 호스트 이름(데스크톱 앱은 서버 주소의 호스트), 다른 노드는 `api_address`의 호스트(IPv6는 대괄호); 특정 주소에만 묶인 포트는 그 주소(루프백이 아닌 첫 주소). 22·21·23·25·53·110·143·465·587·993·995·1433·1521·1883·3306·5432·5672·6379·8883·9092·11211·27017과 UDP는 말만
  - 타일 → 기존 화면: 관리 스택은 `/docker/stacks/<name>`, 라벨로만 보이는 스택은 그 노드의 `/docker/containers?search=<name>`, 컨테이너는 그 노드의 `/docker/containers?container=<id>`. 모두 링크다(`NodeLink`). 데이터센터 범위에서는 주소에 그 노드를 단다(`?node=<id>`, `hrefWithNode`) — 셸이 주소의 서버를 고르므로 새 탭이나 북마크로 열어도 그 노드의 화면이다. 노드 범위의 링크는 노드를 달지 않는다(셸이 지금 서버를 다시 붙인다). 컨테이너 화면의 검색은 이름·이미지와 함께 compose 프로젝트 라벨도 찾는다(라벨로만 보이는 스택의 컨테이너가 프로젝트 이름 없이 지어져 있어도 나온다)
  - **호스트에서 직접 듣는 서비스** (`<details>`): 열 때마다 `/system/portmap`을 묻고 컨테이너 포트가 아닌 행만 "sshd :22"처럼 보인다. 닫혀 있으면 묻지 않는다
  - **가상 머신·LXC N** (Proxmox VE 노드, 스택 위): `GET /system/guests`의 게스트를 vmid 순으로. 타일은 이름(없으면 "VM 130"), 상태 말(실행 중 / 중지됨 / 일시 중지됨 / 일시 중단됨 / 알 수 없음, 그 밖의 말은 Proxmox가 보낸 그대로 — 실행 중만 색), "VM 101 · CPU 4 · 메모리 1.0 GB / 4.0 GB"(멈춘 게스트는 할당량만, CPU는 소수 둘째 자리까지), 태그. 링크가 아니다(게스트 화면이 없다). 시작·중지 없음, 확인 필요에 들지 않고 합계에도 더하지 않는다. 목록을 받지 못하면(`PVE_GUESTS_ERROR` 등) 묶음 제목 아래 "목록을 불러오지 못했습니다."와 이유 — "게스트 없음"으로 그리지 않는다. 404(이 경로가 없는 이전 버전 노드)나 빈 목록이면 묶음이 없다
  - **어느 게스트가 어느 서버인가**: 게스트의 MAC 하나가 노드 X의 인터페이스(`GET /network/interfaces`의 `mac_address`) MAC과 같으면(대소문자 무시) 그 게스트는 X다(`guestServers`, `running.ts`). 빈 주소·전부 0인 주소는 맞추지 않고, 두 노드에 같이 있는 주소는 어느 쪽도 가리키지 않으며, 게스트는 자기 호스트를 가리키지 않고, 두 노드를 가리키는 게스트는 아무것도 가리키지 않는다. 한 노드를 여러 게스트가 가리키면 그중 실행 중인 하나만(정확히 하나가 아니면 아무도 아님 — 주소를 유지한 채 복원한 백업은 멈춘 사본이다). 호스트가 자기 게스트의 게스트가 되는 고리는 주어진 순서에서 뒤의 것을 버린다. 맞은 타일은 "클러스터 노드 <이름>" 링크 — 데이터센터 범위는 같은 페이지의 그 노드 구역(`#running-node-<id>`)으로 스크롤하고 구역 머리에 초점(찾기가 그 구역을 숨겼으면 검색어를 먼저 지운다), 노드 범위는 그 노드를 주소에 단 `/running?node=<id>`
  - 찾기: 스택·컨테이너·서비스 이름과 게스트 이름·vmid로 타일을 거른다(노드 전체). 불러온 것 중 맞는 것이 없으면 그렇다고 말하고 [검색어 지우기]. 불러오지 못한 노드는 찾는 동안에도 이유를 보인다
  - 비어 있으면(Docker는 있고 아무것도 없음) "아직 돌고 있는 것이 없습니다"와 앱 스토어·Docker › 스택 링크
- **보기 전환**: ⋯의 `캔버스로 보기`/`보드로 보기`(지금 아닌 쪽 하나). 고른 것은 `localStorage` `sfpanel-running-view`에 남고, 기본은 어느 기기에서나 보드(휴대폰과 화면 낭독기를 위한 형태). 예전의 네트워크·랙 보기는 구성도의 기기·랙 탭이 됐다: 저장값이 `network`나 `rack`이면 실행 현황(`/running`·`/cluster/running`)은 보드를 묻기 전에 `/map`·`/map/rack`으로 보내고(replace, `lib/running.ts` `readRunningView` → `useMovedView`), 구성도가 열리면(`MapPage`의 마운트 effect, `settleMovedView`) 저장값을 `board`로 고친다 — 그 뒤로는 보드. 고치는 쪽이 실행 현황이 아니라 구성도인 것은, 이동이 구성도에 닿지 못하면(구성도 코드가 오기 전에 다른 곳으로 가면) 저장값이 남아 다음에 실행 현황을 열 때 다시 보내게 하려는 것이다. 보내는 `<Navigate>`와 같은 커밋에서 도는 셸의 "다시 붙이기"는 주소가 이미 바뀐 것을 보고 비켜선다(`useServerScope`) — 그러지 않으면 옛 주소에 `?node=`를 붙여 이동을 덮는다. 찾기 칸은 보드·캔버스를 거른다. 캔버스 보기에는 합계와 확인 필요 목록이 없다 — 그래서 타일이 스스로 말한다: 같은 상태 말에 더해, 확인이 필요한 타일은 모서리의 경고 표시와 "확인 필요"라는 말(화면 낭독기용)을 지닌다(빨간 테두리만으로 구별하지 않는다)
- **캔버스** (`running/canvas/RunningCanvas.tsx`, `React.lazy` + "캔버스를 불러오는 중…" `Suspense`): 보드와 같은 데이터를 지도로. 서버마다 상자 하나(사용자 정의 노드 `ServerBox`) — 보드의 노드 머리(이름, 종류, 상태 말, CPU·메모리·디스크)와 그 아래 게스트·스택·독립 컨테이너의 작은 타일(이름, 상태 말, n/m — 포트 칩 없음, `words.ts`의 같은 함수). 스택·컨테이너 타일은 보드와 같은 곳으로 가는 링크이고(`nodrag nopan` — 누르면 상자를 끌거나 화면을 옮기지 않는다), 게스트 타일은 링크가 아니다. 이름은 한두 줄, 그보다 길면 잘리고 `title`과 접근 가능한 이름에 전체가 남는다. 할 말이 있으면(응답 없음·불러오는 중·실패·Docker 없음·비어 있음·게스트 실패) 보드와 같은 말이 한 줄. 한 번 읽은 뒤 갱신에 실패한 노드는 마지막으로 본 내용을 그린 채 "갱신하지 못해 HH:MM에 본 내용을 보여 줍니다"를 그 묶음 위에 쓴다(찾는 중에도)
  - **선** (`canvas/GuestEdge.tsx`, 사용자 정의 선 `guest`): 클러스터 노드인 게스트의 타일 오른쪽에서 나와, 호스트 상자 옆 틈의 세로 통로로 꺾고, 서버들이 놓인 줄 **위**의 가로 길을 따라가, 그 서버 상자의 윗변(왼쪽에서 `CANVAS.anchorX`)으로 내려온다 — 상자를 지나지 않고 돌아간다(`runningLayout.ts` `edgePoints`/`edgePath`, 모서리는 둥글게). 선마다 자기 통로와 자기 길이 있고(`Route { channel, lane }`, `layoutBoxes`가 계산), 서로 교차하지 않는다. 움직이지 않음, `--muted-foreground` 색, 접근 가능한 이름 "pve-host의 VM delta-vm → delta-node"(`role=img`). 그 밖에는 선이 없고 루트 노드도 없다. 선의 끝은 게스트 타일 안의 핸들인데, 타일은 그 게스트가 노드라는 것이 알려진 뒤에야 핸들을 갖는다(인터페이스 읽기는 캔버스가 그려진 뒤에 온다). 라이브러리는 상자를 잴 때만 핸들을 읽고 크기가 바뀔 때만 다시 재므로, 상자들이 바뀔 때마다 `useUpdateNodeInternals`로 핸들을 다시 읽는다 — 그러지 않으면 같은 크기의 상자에 생긴 핸들은 읽히지 않아 선이 그려지지 않았다. 상자는 잰 크기(`measured`)를 넘겨받은 채로 바뀌므로 갱신 때마다 숨었다 다시 나타나지 않는다
  - **배치** (`runningLayout.ts` `layoutBoxes` → `{ placed, routes }`): 누구의 게스트도 아닌 서버가 한 묶음의 머리. 그 서버의 게스트인 서버들은 **그 옆에 한 줄로**, 윗변을 맞춰 놓고(각자 다시 자기 묶음의 머리가 된다) — 게스트 타일과 같은 높이에 세로로 쌓으면 Proxmox 호스트 하나에 노드인 VM이 넷일 때 화면의 세 배 높이가 됐다. 줄 위에는 선이 지날 자리를 선 개수만큼 비운다. 줄의 순서는 가장 아래 게스트 타일의 서버가 먼저(호스트에 가장 가깝게) — 그 순서에서 선이 서로 교차하지 않는다(가장 아래 타일: 가장 바깥 통로·가장 낮은 길, 가장 위 타일: 가장 안쪽 통로·가장 높은 길). 묶음들은 보드 순서대로 줄에 놓되, 캔버스 영역의 가로세로 비(열 때와 "자동 정렬" 때 잰다 — 창 크기를 바꾸는 동안에는 다시 놓지 않는다)에서 전체가 가장 크게 보이는 줄바꿈을 고른다: 넓은 화면에서는 옆으로 나란히, 휴대폰에서는 위아래로. 상자 크기는 줄 수와 같은 상수(`CANVAS`)로 계산하고 상자도 그 상수대로 그려서 처음 배치에 잴 것이 없고 배치와 그림이 어긋나지 않는다. 찾기는 상자를 줄일 뿐 옮기지 않는다(배치는 거르기 전 내용으로)
  - **조작**: 배경을 끌어 이동(터치는 한 손가락), 휠·핀치·조작 버튼(확대, 축소, 화면에 맞추기)으로 확대, 상자를 끌어 옮기면 그 자리가 `localStorage`(`sfpanel-running-canvas:cluster`, 노드 범위는 `sfpanel-running-canvas:node:<id>`)에 노드 ID별로 남는다 — 없어진 노드의 자리는 버리고 새 노드는 계산된 자리, 읽을 수 없는 값은 무시. "자동 정렬"이 그 자리를 지우고 계산된 배치로 화면에 맞춘다. 그 밖엔 읽기 전용: 잇기·선택·삭제·키보드 이동 없음(`nodesConnectable`·`elementsSelectable`·`nodesFocusable`·`edgesFocusable` false, `deleteKeyCode` null, `disableKeyboardA11y`). Tab으로 닿은 타일이 화면 밖이면 화면이 그리로 옮겨 간다
  - **화면 맞춤**: 캔버스는 노드들이 답하기 전에 뜬다 — 상자는 비어서 그려졌다가 채워지고, 어느 게스트가 어느 노드인지 알려지면 자리도 바뀐다. 그래서 보기는 한 번만 맞추지 않고, 배치의 범위(`computed.placed`와 옮겨 둔 자리의 바깥 경계)가 바뀔 때마다 다시 맞춘다 — 운영자가 보기를 잡기 전까지만: 끌거나, 확대·축소하거나(휠·핀치·버튼), 상자를 옮기거나, Tab으로 화면 밖 타일에 갔으면 그 뒤로는 그대로 둔다. "자동 정렬"과 "화면에 맞추기"가 다시 따라가게 한다. 찾기는 자리를 바꾸지 않으므로 입력하는 동안 보기가 움직이지 않는다
  - **모양**: 라이브러리 CSS 변수를 패널 토큰으로 덮는다(`canvas.css`: 배경 `--background`, 점 `--border`, 선 `--muted-foreground`, 조작 버튼 `--card`/`--foreground`/`--border`, 버튼 36px, `:focus-visible` 링). `colorMode`는 `<html>`의 `.dark`를 따르며 열린 채로 테마가 바뀌어도(`sfpanel:themechange`) 따라간다. 움직임 줄이기를 고르면 화면 맞추기·자동 정렬·Tab 이동도 애니메이션 없이. 라이브러리 기본 출처 표시 대신 패널이 "React Flow" 링크(12px, 새 탭 안내 포함)를 그린다(`proOptions.hideAttribution`). 이름: 캔버스 `aria-label` "실행 현황 캔버스", 상자 `role=group` + 노드 이름, 조작 버튼은 `ariaLabelConfig`로 한국어·영어
  - **크기와 읽기**: 캔버스는 영역에 맞춰 그려지므로 영역이 클수록, 배치가 작을수록 글자가 크다. 그래서 (1) 캔버스 보기에서는 페이지의 1400px 열 제한을 풀어 가로를 다 쓰고(`Frame wide`), 높이는 창 아래까지(`CANVAS_AREA` = `max(70dvh, 100dvh − 19rem)`, 최소 20rem — 불러오는 동안의 자리 표시도 같은 크기), (2) 상자의 줄을 촘촘히 한다(`CANVAS`: 타일 한 줄 30px·줄 간격 4px, 상자 사이 20px, 묶음 사이 36px, 호스트 옆 통로 88px — 스택 스무 개짜리 상자가 800px 이하), (3) 글자는 그 안에서 키운다(서버 이름 17px, 타일 이름 14px, 상태 말 12px), (4) 선은 2px, (5) **크게 보기**(`running.canvas.expand` ↔ `restore`): 캔버스가 창 전체를 덮고(`fixed inset-0`) 그 동안 뒤의 페이지는 `inert`(Tab이 캔버스 밖으로 나가지 않는다), Esc나 같은 버튼으로 돌아온다. 크기를 바꾸면 그 영역의 비로 다시 배치하고 다시 맞춘다. 처음 치수로는 실제 클러스터(서버 6, 게스트 18, 스택 36)가 1920px 화면에서 61%로 그려져 타일 이름이 8px였다
  - **휴대폰**: 캔버스는 제목·찾기 아래 `70dvh`(최소 20rem), 핀치와 한 손가락 이동, 페이지는 옆으로 스크롤되지 않는다
- **불러오기**: 노드마다 `api.getComposeProjects(node)` + `api.getContainers(node)`를 한 번에 세 노드까지(`useRunningBoard.ts`), 노드마다 따로 그린다 — 느리거나 실패한 노드가 다른 노드를 붙잡지 않는다. 온라인이 아닌 노드는 묻지 않고 그렇다고 말한다. 404나 `DOCKER_UNAVAILABLE`은 오류가 아니라 "Docker가 설치되어 있지 않거나 실행 중이 아닙니다" 한 줄. 첫 불러오기 실패는 `ListLoadState` 오류(이유 + 다시 시도), 갱신 실패는 마지막으로 본 내용을 두고 그 시각과 다시 시도. 15초마다(`useVisibleInterval`, 보일 때만, 탭으로 돌아오면 바로) 스스로 다시 읽으므로 새로 고침 버튼은 없다. 데이터센터 범위는 `api.getClusterOverview()`(노드·지표)와 `api.getClusterStatus()`(이 브라우저가 붙은 노드), 노드 범위는 `/system/overview`(호스트 이름·지표) 게스트(`api.getGuests(node)`)는 같은 차례에 따로 묻고 따로 그린다 — 게스트를 못 받은 노드도 스택은 그대로. 인터페이스(`api.getNetworkInterfaces(node)`)는 어느 노드든 게스트가 있을 때만, 온라인 노드에만, 방문 동안 노드마다 한 번(실패한 노드는 다음 갱신에 다시) 묻고, 못 받은 노드는 맞는 게스트가 없을 뿐 오류를 보이지 않는다. 노드 범위는 이 노드에 게스트가 있을 때 `/cluster/nodes`로 다른 노드를 안다
- **제목 수준**: 페이지 제목은 `Section`의 `<h1>`이고, 그 아래는 차례로: `/running`은 묶음 제목이 `<h2>`, `/cluster/running`은 노드 구역이 `<h2>`이고 그 안의 묶음이 `<h3>`(`running/Heading.tsx`)

### Map (구성도)
- **경로·데이터**: `/map`(기기 탭, 인덱스)과 `/map/rack`(랙 탭). `web/src/pages/Map.tsx`(`MapPage`) + `web/src/pages/map/**`(`MapDevices`·`MapRack`, 탭이 받는 값은 `mapContext.ts`의 `MapContext` — 서버들(`BoardSection[]`)·범위·`round`·찾기 말). 메뉴 `모든 서버` 묶음의 항목(`scope: 'fleet'`)이라 두 모드 모두에 있고 주소에 `?node=`를 달지 않으며, 탭 제목에도 서버 이름이 없다. 클러스터 모드(셸의 `clusterEnabled === true`)는 실행 현황과 같은 `useClusterBoard`로 `/cluster/overview`의 **모든 온라인 서버**를 읽는다 — 서버 고르기가 무엇을 들고 있든 같고, 스캔할 서버는 망마다 화면 안에서 고른다. 단일 서버(그리고 셸은 클러스터로 알았지만 이번 로드의 상태가 아니라고 답한 경우)는 `useNodeBoard`로 이 서버 하나. 모드를 아직 모르면 머리 아래 `LoadingBlock`. 서버 목록은 실행 현황처럼 15초마다(`useVisibleInterval`, 보일 때만) 다시 읽고(어느 서버가 온라인인지, Proxmox 게스트), 스캔·포트·랙은 탭을 열 때와 ⋯의 새로고침을 누를 때만(`round`) 읽는다. 노드 목록을 못 받으면 탭 줄 아래 `ListLoadState` 오류("클러스터의 노드 목록을 불러오지 못했습니다" + [다시 시도])
- **머리**: 제목 `구성도`, ⋯에 새로고침, 탭 줄 `기기 · 랙`(이름이 `구성도`인 navigation). `/map`은 `/map/rack`의 앞부분이라 `기기` 탭은 정확히 `/map`에서만 켜진다(다른 탭 주소의 앞부분인 탭은 `NavLink end`). 망 카드·`서버별 네트워크·포트`·랙 카드의 제목은 `<h2>`
- **기기 탭** (`/map`, `map/MapDevices.tsx` → `running/network/**`, 판정은 `web/src/lib/netmap.ts` — 순수 함수, `netmap.test.ts`): 위에 찾기 칸(`components/SearchField.tsx`, 이름표 "주소·이름·제조사·MAC·포트로 기기 찾기"), 그 아래 노드가 붙어 있는 망마다 카드 하나(망 구성도), 그 아래 서버별 네트워크·포트. 끌기·확대가 없는 자동 배치라 글자 크기가 어느 화면에서나 같다(휴대폰은 한 열)
  - **데이터** (`network/useNetworkView.ts`): 온라인 노드마다 `api.getLanScan(node)`(`GET /network/scan`)·`api.getNetworkInterfaces(node)`·`api.getPortMap(node)`를 한 번에 세 노드까지, 탭을 열 때와 [새로 고침]을 누를 때만 읽는다 — 서버 목록의 15초 갱신에는 타지 않는다(포트맵은 노드의 소켓을 전부 훑는다). 스캔 중인 노드만 2초마다 다시 묻는다. 404(이 라우트가 없는 옛 노드)는 오류가 아니라 "지원하지 않음"이고, 갱신 실패는 마지막으로 본 내용을 둔다
  - **망과 구간** (`networkEntries`): 여러 노드가 같은 망을 스캔했을 수 있다. CIDR이 같고 MAC을 하나라도 같이 본 결과는 같은 망이고(두 곳이 같은 `192.168.0.0/24`를 써도 섞이지 않는다) 그중 **가장 최근 것 하나만** 그린다 — 지도는 한 번의 스캔이지 여러 번의 기억이 아니다. 스캔이 그 노드의 인터페이스를 봤거나 그 노드가 스캔했으면 그 망의 노드이고, 둘 다 아니면(그때 꺼져 있었다) CIDR이 같고 그 노드의 게이트웨이가 스캔의 게이트웨이이거나 스캔이 본 기기일 때. 스캔하지 않은 망은 **CIDR만으로** 한 장에 묶는다 — 게이트웨이까지 보고 묶으면, 한 대만 다른 라우터로 나가는 LAN이 카드 두 장이 됐다. 어떤 스캔에도 들지 않은 망은 "아직 스캔하지 않음" 카드로, 그 망의 노드 이름과 함께
  - **기기 분류** (`segmentOf`): 게이트웨이(그 망의 **어느 노드든** 기본 경로로 쓰는 주소 — 스캔한 노드의 것과, 지금 그 망에 있는 노드마다의 것. 둘 이상일 수 있고 카드를 펼치면 "기본 경로로 쓰는 서버"가 나온다) / 서버(MAC이 어느 한 노드의 인터페이스 주소이거나 스캔한 노드 자신 — 두 노드에 같이 있는 MAC은 아무도 아님) / 게스트(MAC이 Proxmox 게스트의 NIC — 같은 MAC의 게스트가 여럿이면 실행 중인 하나만) / 그 밖의 기기. 게스트와 VM인 서버는 그 호스트가 같은 망에 있으면 호스트 **안에** 그린다. 게이트웨이는 무엇 위에서 돌든 맨 위에(여럿이면 나란히) 두고, 노드는 자기 자신의 게스트가 되지 않으며, 호스트끼리 고리를 만들지 않는다. 모든 목록은 주소의 숫자 순
  - **주소 충돌**: 스캔에서 응답한 주소가 어느 한 노드의 인터페이스 주소(IPv4, 두 노드가 같이 보고하면 주인 없음)인데 그 MAC이 그 노드의 어느 인터페이스 것도 아니면 — 그 노드의 인터페이스를 읽었고, 스캔한 노드 자신이 아닐 때 — 다른 기기가 그 주소를 쓰는 것이다(`MapDevice.conflict`, `Segment.conflicts`). 그 기기는 서버로 그리지 않고 빨간 테두리와 "주소 충돌: 이 주소는 서버 X의 것입니다"를 달며, 망 카드 맨 위에 `role=alert` 한 줄(`data-testid="net-conflict"`: 주소, 서버 이름, 응답한 기기의 이름과 MAC, DHCP에서 예약하거나 범위에서 빼라는 안내)을 찾기와 무관하게 보인다. 처음 실제로 돌린 LAN에서 스마트 플러그가 서버의 주소를 쓰고 있었고, 화면은 그것을 기기 하나로만 그렸다
  - **구성도** (`network/Diagram.tsx`, 선은 `network.css`): 인터넷 → 게이트웨이 → 줄기 → "서버 n · 가상 머신·LXC m" 묶음 → "그 밖의 기기 n" 묶음. 카드는 페이지가 직접 줄로 자른다(`rowsOf`, 한 줄의 열 수는 `ResizeObserver`로 잰 폭에서 `columnsFor` — 카드 최소 196px). 그래서 선의 끝을 재지 않고 CSS로 그린다: 블록마다 자기 높이만큼의 줄기 조각(마지막 블록은 자기 가로선에서 끝남 — 블록은 `.nm-rows` 바로 아래에 평평하게 있어야 한다), 줄마다 가로선, 카드마다 내려오는 선. 게스트가 있는 서버는 한 줄을 통째로 차지하는 옅은 상자이고 그 안에 게스트들이 같은 방식으로 매달린다
  - **카드** (`DeviceCard`): 주소가 첫 줄(망이 공유하는 앞부분은 흐리게, 기기를 가르는 끝자리는 굵게 — /24 이상은 끝 한 자리, 더 넓으면 두 자리, `addressParts`), 이름(노드 이름 → 게스트 이름 → DNS 이름 → 제조사 → "이름 없음", `deviceName`), 한 줄 설명(게이트웨이·서버, "여기서 스캔함", `VM 101`(호스트 안에서는 호스트 이름을 다시 쓰지 않는다), DNS 이름, 제조사 — 노드와 게스트의 제조사는 늘 하이퍼바이저 이름이라 쓰지 않는다; 아무것도 없으면 MAC). 종류는 아이콘 칸의 색과 그림으로도, 말로도. 포트 칩은 여섯 개까지(넘으면 다섯 개와 `+n`): 브라우저가 열 만한 포트(`WEB_PORTS`, 443·8443·8006 등은 https)는 새 탭 링크, 나머지는 번호와 아는 이름(`22 SSH`) — nmap의 서비스 이름은 표에서 찾은 것이라 쓰지 않는다. 카드 윗부분(`<summary>`)을 누르면 주소·MAC·제조사·DNS 이름·열린 포트 전체가 펼쳐진다. 포트 확인이 포기한 기기는 "포트 확인 시간 초과"
  - **스캔** (`network/ScanControl.tsx`): 망 카드 머리의 [스캔]/[다시 스캔]. 스캔할 수 있는 노드(온라인·nmap 있음·스캔 가능한 망)가 둘 이상이면 "스캔할 서버" 선택 — 기본은 마지막으로 스캔한 노드(`defaultScanner`). "열린 포트도 확인"은 기본 켬이고 `localStorage` `sfpanel-netmap-ports`에 남는다. 누르면 `api.startLanScan(network, ports, node)`, 진행 중에는 "<노드>에서 … 찾는 중… n초"(브라우저 시계로 센다)와 [중지](`api.cancelLanScan`), 그동안 이전 결과는 그대로 보인다. 끝이 실패·시간 초과·중지면 위에 한 줄로 알리고 이전 결과를 둔다. 아무도 스캔할 수 없으면 이유를 말한다: nmap 없음([nmap 설치] — 그 자리에서 `api.installPackage('nmap', node)`로, 브라우저가 고른 노드가 아니라 nmap이 없는 그 노드에 설치하고 그 노드를 다시 읽어 [스캔]을 낸다. 누른 버튼은 설치와 함께 사라지므로 포커스는 [스캔]으로 가고, [스캔]의 설명이자 `role="status"`인 `<노드>에 nmap을 설치했습니다.`가 무슨 일이 있었는지 말한다. 실패하면 이유를 한 줄로), /20보다 넓음, 노드가 응답 없음
  - **기기 대장** (`knownDevices`, `netmap.ts`): 노드마다 MAC 기준 대장을 갖는다(`GET /network/scan`의 `devices` — 없으면 0.90 노드). 화면은 모든 노드의 대장을 하나로 읽는다: 이름표(이름·메모·종류)는 `labelled_at`이 가장 늦은 것, 처음 본 때는 가장 이른 것, 마지막으로 본 때는 가장 늦은 것이고 그 노드가 본 주소·제조사가 그 기기의 것. 이름표를 쓸 때는 그 망의 **온라인이고 대장을 가진 노드 전부**에 같은 `labelled_at`으로 보낸다(`labelTargets`, `useNetworkView.saveDevice` — 노드 하나가 사라져도 이름표가 남고, 꺼져 있던 노드의 옛 이름표는 읽을 때 진다). 그 시각은 이 기기의 시계가 아니라 `writeTime(이전 이름표의 시각, 지금)` — 둘 중 늦은 쪽에서 1ms 뒤다: 노드는 시각이 이른 이름표를 버리므로, 시계가 앞선 기기가 쓴 이름표를 시계가 맞는 기기에서 고치면 그 수정이 말없이 사라지던 것을 막는다(v0.93.0). 하나라도 받으면 성공이고, 아무도 못 받으면 그 이유를 카드에 쓴다
  - **카드의 이름표**: 카드를 펼치면 이름·종류·메모 칸과 [저장](`LabelForm` — 노드와 게스트는 자기 이름이 있으므로 메모만). 이름은 노드 이름 → 게스트 이름 → **적은 이름** → DNS 이름 → 제조사 순. 종류(공유기·스위치·무선 AP·NAS·PC·휴대폰·TV·카메라·프린터·IoT·기타)는 아이콘과 설명 줄의 말이 되고 `data-kind`가 된다(게이트웨이·서버·VM/LXC는 망이 정한 것이 먼저). 메모는 카드 앞면에 두 줄까지. 찾기는 적은 이름과 메모도 본다
  - **네트워크 장비 줄**: 종류가 공유기·스위치·무선 AP인 기기(게이트웨이와 노드 제외)는 게이트웨이 바로 아래 "네트워크 장비 n" 묶음에 선다(`Segment.gear`). 스캔은 스위치와 같은 제조사의 스마트 플러그를 가리지 못하므로 자동으로 정하지 않는다 — 운영자가 말한 것만
  - **안 보이는 기기**: 대장에 있고 그 망에서 마지막으로 봤는데 그려진 스캔에 없는 기기는 이름표가 있거나 7일 안에 본 것만 남긴다(`absent`): 점선 테두리와 "안 보임 · 마지막 <때>"라는 말로 — 글자를 흐리게 하지 않는다 — 노드면 서버로, 게스트면(멈춘 VM) 호스트 안에. 머리줄에 "안 보임 n". 펼치면 [잊기](모든 노드의 대장에서 지움). 기기 수("기기 n대")는 스캔이 찾은 것만 센다
  - **새 기기**: 그 망의 첫 스캔 뒤에 처음 나타났고(첫 스캔의 1분 안에 본 것은 제외), 7일이 안 됐고, 이름표도 확인도 없는 기기에 "새 기기" 표시(`fresh`). [확인함]을 누르거나 이름표를 달면 사라진다
  - **주소 충돌 의심**: 노드의 기록에서 한 주소를 두 MAC이 겹치는 기간에 썼으면(`conflicts`) 망 카드 위에 노란 한 줄(`data-testid="net-suspect"`)과 그 기기의 카드에 한 줄. 확실한 충돌(위)이 같은 주소에 있으면 의심은 따로 말하지 않는다
  - **지켜보기와 깨우기** (`LabelForm`): 이름표에 "지켜보기"(`watch`)가 더해졌다 — 이름·메모와 함께 같은 시각으로 모든 노드에 쓰이고, 켠 기기의 카드 앞면에 "지켜보는 중". 알릴지는 **그 망을 스캔하는 서버**의 알림 규칙(`구성도: 지켜보는 기기 꺼짐`)이 정한다 — 노드는 자기가 끝낸 스캔을 자기 규칙으로만 판정한다. 그래서 지켜보기 설명 바로 아래에 그 규칙으로 가는 앱 안 링크(`alertRulesLink`, `DeviceActions.rules`)가 있다: 클러스터에서는 "<서버>의 알림 규칙" → `/settings?tab=alerts&node=<id>`, 그 서버는 `rulesNode`가 고른다(그 망을 자동 스캔하는 서버 → 마지막으로 스캔한 서버 → 스캔을 맡길 서버(`defaultScanner`), 아무도 없으면 링크 없음) — `node`를 달지 않으면 규칙이 지금 보는 서버에 생겨 아무 스캔도 판정하지 않는다. 단일 서버는 "알림 규칙" → `/settings?tab=alerts`. 지켜보기는 [저장]을 눌러야 쓰이므로, 저장하지 않은 바뀐 값이 있을 때 이 링크(수정 키 없는 왼쪽 클릭·Enter)는 먼저 저장하고 저장이 되면 그때 규칙으로 간다 — 안 되면 그 자리에서 오류(`role=alert`)를 보이고 체크는 남는다. 바뀐 것이 없으면 그냥 링크다. [깨우기]는 대장이 본 적 있는 기기(`firstSeen > 0`)에, 스캔한 노드 자신만 빼고 보인다: `useNetworkView.wakeDevice`가 그 망의 온라인 노드 중 **자기 대장에 그 MAC이 있는** 노드(마지막으로 스캔한 노드 먼저, `wakeNodes`)에 `api.wakeLanDevice(mac, 그 노드가 부르는 망)`을 보낸다 — 노드는 아는 기기만 깨운다. 보낸 뒤 "매직 패킷을 보냈습니다. 기기에서 Wake-on-LAN이 켜져 있어야 켜집니다."(`role=status`); 켜졌는지는 다음 스캔이 말한다
  - **자동 스캔** (`ScanControl`의 `Schedule`): "스캔할 서버"로 고른 노드가 대장을 가졌으면 "자동 스캔(<노드>)" 선택(끔·15분·1시간·6시간·하루)과, 켰을 때만 "하루 한 번 포트도 확인". 고르는 즉시 `api.setLanSchedule`(그 노드에) — 그 망에 있는 클러스터 노드들의 주소와 MAC 전부(`knownNodes`)를 함께 보내, 노드가 스스로 충돌을 알아보고 멈출 수 있게 한다. 고른 값은 답이 오기 전에도 그대로 보인다. 아래에 다음 스캔 시각 또는 멈춘 이유(주소 충돌·nmap 없음·그 망에 더는 없음), 다른 노드의 자동 스캔도 한 줄씩. 주소 충돌이 있는 망에서는 [다시 스캔] 아래에 "충돌이 있는 동안 스캔하면 … 통신이 끊길 수 있습니다"를 쓴다(막지는 않는다): 중복 주소가 있는 LAN에서 ARP 스캔은 스캔한 서버의 ARP 표를 뒤집을 수 있다
  - **포트의 때**: 기기만 찾은 스캔은 앞서 찾은 포트를 지우지 않는다(`ports_at`). 머리줄은 그 스캔이 포트를 봤으면 "포트 확인함", 앞선 스캔의 것이면 "포트는 <때>에 확인", 한 번도 안 봤으면 "기기만 찾음"
  - **서버별 네트워크·포트** (`network/ServerNetwork.tsx`): 서버마다 접히는 카드(서버가 둘 이하면 펼친 채). 머리에 이름·첫 주소·"열린 포트 n · 서버 안에서만 m". 네트워크: 주소가 있는 인터페이스(기본 경로 것이 먼저, 링크 로컬 IPv6는 뺌)와 MAC, Docker 브리지 등 내부 망은 개수만(`serverInterfaces`). 포트: 포트맵의 `addresses`로 누가 닿는지를 가른다(`exposure`) — `*`·`0.0.0.0`·`::`이 있으면 "모든 주소", 루프백이 아닌 주소가 있으면 그 주소, 루프백뿐이면 "서버 안에서만"(접힌 목록으로 따로), 노드가 말하지 않았으면(옛 노드) "알 수 없음"이며 닿는 쪽으로 센다. 줄마다 포트/프로토콜 · 닿는 범위 · 컨테이너(스택) 또는 프로세스 · 방화벽 규칙
- **랙 탭** (`/map/rack`, `map/MapRack.tsx` → `running/rack/**`, 규칙은 `web/src/lib/rack.ts` — 순수 함수, `rack.test.ts`; v0.93.0): 운영자가 그리는 랙. 랙이 옆으로 나란히 서고(휴대폰은 한 열), 칸마다 서버·기기·글자 중 하나가 놓인다. 무엇이 어느 높이에 있는지는 운영자가 말하고, 그 칸이 무엇을 보여 줄지는 패널이 안다. 끌기가 없다 — 빈 칸을 눌러 올리고 한 칸씩 옮기므로 휴대폰과 키보드로 마우스와 같은 일을 한다.
  - **데이터** (`rack/useRackView.ts`): 온라인 노드마다 `api.getRacks(node)`(`GET /network/racks`, 404면 랙을 모르는 버전)·`api.getNetworkInterfaces(node)`·`api.getLanScan(node)`를 한 번에 세 노드까지, 탭을 열 때와 [새로 고침]을 누를 때만 읽는다. 랙은 **노드마다** 저장되고(복제 없음) 화면이 하나로 읽는다(`mergeRacks`): 같은 `id`의 사본 중 `updated_at`이 가장 늦은 것이 그 랙이고, 그것이 지운 표시(`doc.deleted`)면 랙은 없다 — 지울 때 꺼져 있던 노드가 옛 랙을 되살리지 않는다.
  - **저장** (`save`): 랙 하나(또는 그 삭제)를 **온라인이고 랙을 저장하는 노드 전부**에 같은 `updated_at`으로 `PUT /network/racks/:id`. 시각은 `writeTime(고치는 사본의 시각, 지금)` — 고치는 사본보다 항상 뒤다(이 기기의 시계가 그 사본을 쓴 기기보다 느려도). 쓰는 동안은 방금 쓴 것을 그리고(`pending`), 노드를 다시 읽은 뒤 그 답을 그린다. 하나라도 받으면 성공이고, 아무도 못 받으면 랙 카드에 이유를 쓰고 그리던 것을 되돌린다. 물은 노드 중 아직 답하지 않은 것이 있으면(`settling`) 받은 것부터 그리되 **고치지 못한다**(`<fieldset disabled>`, "다른 서버의 답을 기다리는 중입니다…") — 늦게 오는 답이 더 새 사본이거나 삭제 표시일 수 있고, 옛 사본을 고쳐 쓰면 새 사본을 덮는다. 실패한 노드는 답한 것으로 친다.
  - **랙 그림** (`rack/RackView.tsx`): `<ol>`(위에서 아래로, `aria-label` "… 랙, 위에서 아래로") 안에 칸 번호 열과 항목 열의 CSS 그리드(칸 높이 2.5rem). 항목은 차지하는 칸만큼의 행에 걸친 버튼(`data-testid="rack-item"`, `data-kind`·`data-unit`·`data-height`, `aria-pressed`), 빈 칸은 점선 [+] 버튼(`rack-free`, `data-unit`, `aria-label` "U3에 올리기"). 랙이 뒤에 짧아져 밖으로 넘친 항목은 랙 안쪽만 그린다(`slots`, `gridRows`).
  - **칸이 보여 주는 것** (`Face`): 서버는 이름, 2칸 이상이면 첫 주소, 물리 포트의 등(`Lamps` — 링크가 있으면 채운 점, 없으면 빈 점, 포트가 4개 이하면 속도 "1G"·"2.5G"·"10G"; `role="img"` "포트 2개 중 1개 연결"), 응답이 없으면 "응답 없음". 포트는 `nodePorts`가 고른다: 종류가 없는 이더넷만(브리지·본드·VLAN·veth·터널 제외, `kind`를 주지 않는 옛 노드는 이름으로). 기기는 대장의 이름과 종류 아이콘(`network/kinds.ts` — 기기 탭과 같은 것), 마지막 스캔이 못 찾았으면 "안 보임", 대장에 없는 MAC이면 "대장에 없음". 글자는 그대로.
  - **고치기**: 빈 칸을 누르면 그 칸 **바로 아래**에 올리기 폼(`AddForm`, `rack-add-form`)이, 항목을 누르면 그 항목 바로 아래에 조작 패널(`ItemPanel`, `rack-item-panel`)이 그리드의 `auto` 행으로 끼어들고 아래 칸들이 밀려난다 — 42U 랙의 발치까지 내려가지 않는다. 올리기: 서버(이미 어느 랙에 있는 서버는 빠짐 — `placed`) · 기기(대장의 기기 중 서버가 아니고 랙에 없는 것) · 글자, 그리고 높이(그 칸 위로 빈 칸만큼, 최대 8U — `roomAt`). 패널: [위로]/[아래로](막히면 꺼짐 — `fits`), 높이, [빼기], 서버면 주소와 포트별 속도·링크. 머리의 [편집]: 이름·높이(들어 있는 것보다 낮게는 안 됨 — `minUnits`)·[랙 삭제](확인 대화상자 뒤). [랙 추가]: 이름과 높이(1~60U), 32개까지.

### Agents (모니터링 에이전트)
- **경로·파일**: `/agents`. `web/src/pages/Agents.tsx` + `web/src/pages/agents/**`(`AgentSettingsCard.tsx`·`AgentServerTable.tsx`·`useAgentStatuses.ts`), 판정은 `agents/agentsModel.ts`(순수 함수, `agentsModel.test.ts`). 메뉴 `모든 서버` 묶음의 그룹 작업 다음 항목(`scope: 'fleet'`, `clusterOnly`, 아이콘 `Radar`)이라 클러스터에서만 보이고 주소에 `?node=`를 달지 않는다. 단일 서버(셸의 `clusterEnabled === false`)는 `<Navigate to="/cluster/overview" replace />` — 배포할 서버 묶음이 없다. 앱(0.2.0 이상)은 메뉴를 브리지에서 읽으므로 따로 고칠 것이 없다
- **머리**: 제목 `모니터링 에이전트`(메뉴 이름과 같다 — 서버 목록·실행 대상의 `에이전트`인 SFPanel 에이전트 서버와 섞이지 않게). 스스로 다시 읽으므로 새로고침 버튼은 없다
- **연결값 카드** (`AgentSettingsCard`, 제목 `연결값` + `클러스터 공통` 표시): Zabbix(서버 — passive, 쉼표 목록 · active 주소 `호스트[:포트]` · 자동 등록 메타데이터)와 Wazuh(매니저 주소 · 그룹 — 비우면 default · 에이전트 버전) 두 묶음의 여섯 칸. 버전 칸 아래 "이 버전으로 설치하고 고정(hold)합니다…"(칸의 `aria-describedby`), 그 아래 그룹·메타데이터는 새로 등록하는 서버에만 적용된다는 안내. 고친 값(초안)은 페이지(`Agents.tsx`)가 쥐어 표와 나눈다 — `settingsDirty`가 초안이 저장된 값과 다른지(되돌려 같아지면 아니다) 본다. 값은 열 때 한 번 `api.getAgentSettings()`로, [저장]은 `api.putAgentSettings`로 여섯 값만(`{ zabbix: { server, server_active, host_metadata }, wazuh: { manager, groups, version } }` — `saved`·`updated_*`는 서버가 정한다) 보낸다. 둘 다 `local: true`라 셸이 고른 서버와 상관없이 브라우저가 붙은 매니저에게 묻는다(`?node=`가 에이전트를 가리키면 그 에이전트에는 이 라우트가 없다). 읽기 전에는 칸이 꺼져 있고, 읽지 못하면 "읽지 못함: …"과 [다시 시도]. 저장되면 답한 값이 칸에 남고 "저장했습니다"(`role="status"`)가 다음 고칠 때까지 보인다. `400 SERVER_AGENT_SETTINGS_INVALID`의 `details.field`가 여섯 칸 중 하나면 그 칸 아래에 번역한 문장과 서버의 이유(메시지의 `<field>: ` 뒤)를 두고 칸에 `aria-invalid`·`aria-describedby`, 그 밖의 거부는 버튼 옆 `role="alert"` 한 줄. 카드 아래 [Zabbix 연결값 다시 적용 (N대)]·[Wazuh 연결값 다시 적용 (N대)]: N은 상태를 읽은 온라인 서버 가운데 그 에이전트가 패키지로 설치된(`state === 'installed'`) 서버, 표 순서로(`reapplyNodes`). N이 0이거나, 그 에이전트의 연결값이 없거나, 저장하지 않은 변경이 있으면 꺼지고(`actionState`), 그 아래 이유 줄 "저장하지 않은 변경이 있습니다 — 먼저 저장하세요"·"먼저 <에이전트> 연결값을 저장하세요"(에이전트마다)를 버튼의 `aria-describedby`로 가리킨다(N이 0이면 버튼 이름의 "(0대)"가 이유다) — 실행은 저장된 값을 쓰므로, 고친 값을 저장하지 않고 열면 그 값이 말없이 버려진다
- **배포 버튼**: 표 위의 [Zabbix 배포]·[Wazuh 배포]는 고른 온라인 서버를 고른 순서가 아니라 표 순서로 `nodes`에 담아 그룹 작업의 실행 설정을 연다(`deployHref` → `taskRunHref('builtin/zabbix-agent', { nodes })` = `/cluster/tasks/builtin%2Fzabbix-agent?nodes=m-1%2Ca-1`) — 계획·확인·서버별 기록은 그룹 작업의 것을 그대로 쓴다. 고른 서버가 없거나, 그 에이전트의 연결값이 저장되지 않았거나(`configured`: Zabbix는 두 주소, Wazuh는 매니저), 카드에 저장하지 않은 변경이 있으면(`actionState`) 링크 대신 꺼진 버튼이다. 꺼진 버튼은 `disabled`가 아니라 `aria-disabled`라 탭으로 닿고, 그 아래 이유 줄 "저장하지 않은 변경이 있습니다 — 먼저 저장하세요"(초안이 저장된 값과 다를 때)·"먼저 Zabbix 연결값을 저장하세요"·"먼저 Wazuh 연결값을 저장하세요"(값을 읽었고 그 에이전트의 값이 없을 때, 에이전트마다 한 줄)·"배포할 서버를 고르세요"(고른 서버가 없을 때) 가운데 그 버튼의 것을 `aria-describedby`로 가리킨다
- **서버 표** (`AgentServerTable`, md 이상): 제목(`<h2>`) `서버별 상태`가 이름인 구역(배포 버튼·표·카드가 그 안), 체크 상자 열의 머리는 화면에 보이지 않는 "선택". 서버 목록 순서(`sortNodes` — 리더, 다른 매니저, 에이전트, 이름순)로 행마다 체크 상자(오프라인 서버는 꺼짐, 이름이 접근 이름) · 서버(이름, `KindBadge`, 갱신 실패면 그 이유) · Zabbix · Wazuh, 행은 `data-testid="agent-row-<id>"`. 두 칸이 아직 없으면 한 칸에: 오프라인 → "오프라인"(묻지 않음), 아직 답이 없음 → 불러오는 중(글자만 — 읽는 중이라는 알림은 구역의 `role="status"` 하나가 한다), 404 → "이 서버의 패널이 이 기능을 모르는 버전 — 업데이트하세요", 실패 → "읽지 못함: …"과 [다시 시도]. 표(휴대폰은 카드) 아래에 연결값 카드의 그룹·메타데이터 안내를 한 번 더 둔다 — "주소가 중앙 값과 같음"은 그 둘을 비교하지 않는다
- **에이전트 칸** (`zabbixCell`·`wazuhCell` → `AgentCellView`): 첫 줄은 설치(없음 / 실행 중 — 패키지가 있고 서비스가 `active` / 멈춤 — `inactive`·`failed`일 때만 / 시작하는 중(`activating`) / 다시 읽는 중(`reloading`) / 서비스 상태를 알 수 없음(`unknown`이나 없음) / "서비스: <낱말>"(그 밖의 낱말 그대로) / 옛 에이전트(agentd) — 이 기능 밖 / 패키지 밖 설치 — 건드리지 않음), 버전과 출처(벤더 저장소 / 배포판 패키지 — 패키지 버전이 있을 때만이라, 패키지가 아닌 에이전트에는 출처가 없다), Wazuh가 hold돼 있으면 "고정됨(hold)". 다음 줄은 설정 파일의 주소가 중앙 값과 같은지: "주소가 중앙 값과 같음", "다름: <파일의 값>"(경고색 — Zabbix는 `Server=… · ServerActive=…`), "설정 파일 없음", 연결값이 없으면 "중앙 값 없음". Zabbix는 Server를 집합으로(순서·공백·대소문자 무시), ServerActive를 `호스트:포트`로(포트가 없으면 10051) 비교하고, Wazuh는 `<server>`가 정확히 하나이고 매니저와 같아야 같다. 그룹·메타데이터는 비교하지 않는다. ossec.conf를 읽지 못했으면 그 이유. Zabbix 설정 파일이 정해진 키를 두 줄 이상에 적었으면(`config.duplicates`) "설정 파일에 두 번 이상 적힌 키: Server, …"(경고색). 마지막은 연결(`StatusPill`)과 그 이유(다이얼 오류·로그 줄)·"마지막 keepalive …". **초록은 `connected`뿐이다** — `pending`·`never`·`not_registered`·`stale`은 경고, `unreachable`·`disconnected`·`failing`·`not_running`은 위험, 나머지(`unknown` — 서비스가 시작·다시 읽는 중이거나 읽을 로그가 없을 때, 이유는 노드의 문장 — 포함)는 흐림. 갱신이 실패해 앞서 읽은 답을 두고 있는 행은 모든 연결 표시를 흐림으로 바꾸고(`staleCell` — `connected`도 초록이 아니다, 그사이 에이전트가 떨어졌을 수 있다) 칸마다 "<시각>에 읽은 값"을 둔다. 설치 글자에는 색이 없어서, 서비스가 돌지만 서버에 닿지 않는 에이전트가 붙어 있는 것처럼 보이지 않는다. 없음·옛 에이전트에는 값 비교도 연결도 없다
- **불러오기** (`useAgentStatuses`): `api.getClusterOverview()`의 노드 중 온라인인 것만 줄에 넣어 한 번에 세 대까지(`CONCURRENCY = 3` — 답마다 그 서버에서 3초까지의 TCP 확인이 있다) `api.getAgentStatus(id)`(`GET /agents/status?node=<id>`, 그 서버가 자기 에이전트를 읽어 답함)로 묻고, 답은 행마다 따로 그린다. 30초마다(`useVisibleInterval`, 보일 때만, 탭으로 돌아오면 바로) 다시 묻되, 줄에 있거나 묻는 중인 서버는 다시 넣지 않고, 화면을 떠나면 줄을 비우고 늦게 온 노드 목록으로는 묻지 않는다. 갱신 실패는 마지막 값을 흐리게 두고 이름 아래에 이유를, 첫 실패는 오류를 그린다. 노드 목록을 처음부터 받지 못하면 `ListLoadState` 오류, 받은 뒤 실패하면 목록을 두고 그 위에 무엇이 실패했는지로 시작하는 한 줄 "클러스터의 서버 목록을 다시 불러오지 못했습니다: …"
- **휴대폰** (md 미만): 표 대신 서버마다 카드(`data-testid="agent-card-<id>"`) — 체크 상자와 이름, 그 아래 Zabbix·Wazuh 칸을 차례로. 배포 버튼과 연결값 카드는 같다

### Docker
- **파일**: `web/src/pages/Docker.tsx`
- **기능**: Docker 관리 컨테이너. 경로 없는 레이아웃 라우트로 `/docker/*`와 앱스토어(`/appstore`)를 함께 감싸고 `<Outlet />`으로 서브라우트를 그린다(셸의 Outlet context를 그대로 넘긴다). 제목과 탭 줄은 `Section`이 그린다 — 폭이 어디서나 한 줄이고 이미지·볼륨·네트워크는 `리소스` 메뉴다. ⋯에 전체 정리(Prune, 앱스토어에서는 ⋯가 앱스토어의 것이다). `GET /packages/docker-status`가 `installed: false`면 탭 줄 아래에 패키지의 Docker 상태 카드(설치 버튼)를 그리고, 설치되면 카드를 거두고 탭 화면이 다시 읽는다. 출력 창(`OutputDialog`)은 닫힐 때 포커스를 연 요소에 돌려주는데(Radix는 `DialogTrigger`에만 돌려준다), 설치 버튼은 카드와 함께 사라졌으므로 머리의 열린 탭이 받는다(`returnFocus`).
- **탭 구조** (NavLink, `<Outlet />` 패턴, 레지스트리 `navTabs('/docker')`):
  - `/docker/stacks` (기본값, `/docker`가 `replace`로 옮긴다) -> DockerStacks
  - `/docker/containers` -> DockerContainers
  - `/docker/images` -> DockerImages
  - `/docker/volumes` -> DockerVolumes
  - `/docker/networks` -> DockerNetworks
  - `/appstore` -> AppStore (주소는 `/docker` 밖 그대로, 탭 제목은 `앱스토어`)
- **사용 컴포넌트**: NavLink (react-router-dom), DockerPrune (커스텀), DockerStatusCard·OutputDialog (패키지 화면과 같은 것), Lucide 아이콘

### Docker > DockerStacks
- **파일**: `web/src/pages/docker/DockerStacks.tsx`
- **기능**: Docker Compose 스택 관리 (목록 + 상세를 하나의 컴포넌트에서 처리)
  - 스택 목록 테이블: 이름, 상태 아이콘 (running/partial/stopped), 서비스 수, 실행 중 서비스 수
  - URL 파라미터 `name`으로 스택 선택 시 상세 보기
  - 스택 상세 머리의 `여기서 터미널 열기` → 프로젝트 경로로 `/terminal?dir=<경로>`(클러스터에서는 지금 서버를 단다, `useServerScope().href`)
  - 스택 상세: 서비스 목록 테이블 (이름, 이미지, 상태 배지, 포트), 서비스별 시작/중지/재시작
  - YAML 편집 (ComposeEditor, Monaco Editor)
  - .env 파일 편집 (ComposeEditor)
  - 서비스별 로그 보기 (ContainerLogs) / 셸 접속 (ContainerShell) 다이얼로그
  - 스택 생성/삭제 다이얼로그
  - 스택 Up/Down/Restart 액션
  - **GitHub에서 가져오기** (GitImportForm, `components/compose/GitImportForm.tsx`): repo/branch/경로를 지정해 compose 파일 임포트 (`api.importFromGit`; 백엔드는 v0.49.0부터 go-git 대신 GitHub Contents API 단건 fetch)
  - **스택 업데이트 확인/적용**: `api.checkStackUpdates` → DiffSheet(우측 슬라이드오버, 변경 미리보기) → `api.updateStack` / `api.updateStackStream`(SSE)
  - **서비스별 헬스체크 컴포저** (HealthcheckComposerDialog): PUT/DELETE `/docker/compose/:project/healthcheck/:service`, POST `…/test`
  - 스택 마이그레이션 (MigrateStackDialog, v0.46.0 데이터+이미지 전송 UI / v0.50.0 콜드 데이터 이전·사전 점검 게이트 / v0.51.0 전송 속도 제한): 클러스터 모드에서 다른 온라인 노드로 스택 이전 — 대상 노드 선택, disposition(retain/delete/clone), 덮어쓰기 ack, 전송 속도 제한, 사전 점검 게이트, SSE 진행 로그. 출발·대상 노드에 종류 배지(`KindBadge`). 사전 점검의 `compose-risky`(에이전트 스택의 호스트 권한)는 항목과 확인란으로 보이고 체크 전에는 시작을 막으며 보여 준 항목 문장을 `acknowledgedRisks`로 보냄(대상은 목록에 없는 항목을 거부), `target-unreachable`이면 시작을 막음, 시작 전 거부(409 `ALREADY_EXISTS` 등)는 서버 이유를 그대로 보임
  - **호스트 권한 확인 후 저장**: 저장/생성/임포트가 `COMPOSE_RISKY`로 거부되면(docker.sock, privileged, 호스트 네임스페이스 등) 서버가 알려준 항목을 한 번에 나열하는 확인 대화상자를 열고, 계속하면 같은 요청을 `acknowledge_risks: true`로 다시 보낸다 (`web/src/lib/composeRisk.ts` — 네 개의 제출 경로 공통). `COMPOSE_FORBIDDEN`(패널 자신의 비밀 경로)은 대화상자 없이 에러로만 표시한다 — 어떤 답을 해도 서버가 받지 않는다. 앱스토어 고급 설치도 같은 대화상자를 쓴다: 거부는 SSE 이벤트로 오므로 이벤트의 `code` 필드로 구분하고, 계속하면 `acknowledge_risks: true`로 설치를 다시 스트리밍한다 (`web/src/pages/AppStoreDetail.tsx`; 비밀번호 재확인은 그대로 별도 관문)
- **사용 API**: `api.getComposeProjects()`, `api.createComposeProject()`, `api.getComposeProject()`, `api.updateComposeProject()`, `api.deleteComposeProject()`, `api.composeUp()`, `api.composeDown()`, `api.getComposeServices()`, `api.restartComposeService()`, `api.stopComposeService()`, `api.startComposeService()`, `api.getComposeServiceLogs()`, `api.getComposeEnv()`, `api.updateComposeEnv()`, `api.checkStackUpdates()`, `api.updateStack()`, `api.updateStackStream()`(SSE), `api.importFromGit()`, `api.applyHealthcheck()`, `api.removeHealthcheck()`, `api.testHealthcheck()`, `api.migratePreflight()`, `api.migrateStream()`(SSE), `api.getMigrateTargetInfo()`
- **사용 컴포넌트**: Table, Dialog, Tabs, Button, Input, Label, ComposeEditor, ContainerLogs, ContainerShell, GitImportForm, DiffSheet, HealthcheckComposerDialog, MigrateStackDialog (shadcn/ui + 커스텀)

### Docker > DockerContainers
- **파일**: `web/src/pages/docker/DockerContainers.tsx`
- **기능**: 컨테이너 목록 및 관리
  - 요약 카드 3개 (전체/실행 중/중지됨) - 클릭 시 필터링
  - 검색 (이름/이미지 기준)
  - 컨테이너 테이블: 이름, 이미지, 상태 배지, 리소스(CPU/MEM 실시간 + **스파크라인** ContainerSparkline), 포트, 생성일
  - **(v0.23.0) 독립형 컨테이너 생성 폼**(CreateContainerDialog): compose 없이 이미지(미존재 시 pull)/이름/발행 포트(host/container/proto)/환경변수/볼륨 바인드(읽기전용)/재시작 정책/네트워크/명령어/자동 시작을 입력하는 검증된 폼 (`api.createContainer(spec)`, `CreateContainerSpec`/`PortBindingSpec` 타입)
  - 컨테이너별 액션: 상세정보(Inspect), 터미널(Shell), 시작/중지/재시작, 삭제
  - 상세정보 다이얼로그: Inspect(자원 사용량, 일반정보, 포트, 볼륨, 네트워크, 환경변수) / **관측성(History)** / Logs / Shell 탭
  - **관측성 탭**(ContainerHistoryTab): CPU/메모리 히스토리 차트(1h/6h/24h) + 수명주기 이벤트 타임라인
  - **헬스체크 컴포저**(HealthcheckComposerDialog): healthcheck 설정 생성/삽입
  - 중지/재시작/삭제 확인 다이얼로그
- **사용 API**: `api.getContainers()`, `api.startContainer()`, `api.stopContainer()`, `api.restartContainer()`, `api.removeContainer()`, `api.inspectContainer()`, `api.containerStats()`, `api.getContainerMetrics(id, range)`, `api.getContainerEvents(id, opts)`
- **사용 컴포넌트**: Table, Dialog, Tabs, Button, Input, ContainerLogs, ContainerShell, ContainerHistoryTab, ContainerSparkline, HealthcheckComposerDialog (shadcn/ui + 커스텀)
- **내부 서브컴포넌트**:
  - `ContainerStatsCell`: 개별 컨테이너 CPU/MEM 실시간 표시 (5초 주기 폴링)
  - `ContainerInspect`: 컨테이너 상세정보 패널 (리소스 게이지, 일반정보, 포트, 볼륨, 네트워크, 환경변수)

### Docker > DockerImages
- **파일**: `web/src/pages/docker/DockerImages.tsx`
- **기능**: Docker 이미지 목록 관리
  - 이미지 수 표시
  - 이미지 테이블: RepoTag, ID(짧은), 크기, 생성일, 사용 상태(in_use/used_by)
  - 이미지 풀 다이얼로그
  - 이미지 삭제 확인 다이얼로그
- **사용 API**: `api.getImages()`, `api.pullImage()`, `api.removeImage()`
- **사용 컴포넌트**: Table, Dialog, Button, Input, Label (shadcn/ui)

### Docker > DockerVolumes
- **파일**: `web/src/pages/docker/DockerVolumes.tsx`
- **기능**: Docker 볼륨 관리
  - 볼륨 수 표시
  - 볼륨 테이블: 이름, 드라이버, 마운트포인트, 생성일, 사용 상태(in_use/used_by)
  - 볼륨 생성 다이얼로그
  - 볼륨 삭제 확인 다이얼로그
- **사용 API**: `api.getVolumes()`, `api.createVolume()`, `api.removeVolume()`
- **사용 컴포넌트**: Table, Dialog, Button, Input, Label (shadcn/ui)

### Docker > DockerNetworks
- **파일**: `web/src/pages/docker/DockerNetworks.tsx`
- **기능**: Docker 네트워크 관리
  - 네트워크 수 표시
  - 네트워크 테이블: 이름, ID(짧은), 드라이버, 범위, 사용 상태(in_use/used_by)
  - 기본 네트워크(bridge/host/none) 삭제 방지
  - 네트워크 생성 다이얼로그 (이름 + 드라이버 선택: bridge/overlay/host)
  - 네트워크 삭제 확인 다이얼로그
- **사용 API**: `api.getNetworks()`, `api.createNetwork()`, `api.removeNetwork()`
- **사용 컴포넌트**: Table, Dialog, Button, Input, Label (shadcn/ui)

### AppStore
- **파일**: `web/src/pages/AppStore.tsx`
- **기능**: 앱스토어 (원클릭 Docker Compose 앱 설치)
  - 카테고리 필터 필(pill) — 전체/모니터링/보안/미디어/클라우드/개발/인프라 등
  - 앱 검색 (이름, 설명 기반)
  - 앱 그리드 (3열) — 앱 이름, 설명, 포트, 설치 상태 표시
  - 설치 다이얼로그: 동적 환경변수 폼 (앱별 env 설정), generate 타입은 자동 생성된 비밀번호 표시
  - 설치된 앱은 "설치됨" 상태 필 표시 + Stacks 바로가기 링크
  - 캐시 갱신 버튼
- **사용 API**: `api.getAppStoreCategories()`, `api.getAppStoreApps()`, `api.getAppStoreApp(id)`, `api.getInstalledApps()`, `api.refreshAppStore()`. 설치는 래퍼 없이 직접 `fetch`(SSE 스트림). 고급 모드는 `window.prompt`로 비밀번호 재입력 후 `{advanced,compose,env_raw,password}` 전송
- **사용 컴포넌트**: Dialog, Button, Input, Label (shadcn/ui)
- **사이드바 위치**: Docker 다음, 아이콘: `Store` (lucide-react)
- **내부 서브컴포넌트**: `AppStoreDetailModal` (`web/src/pages/AppStoreDetail.tsx`)

### AppStore > AppStoreDetailModal
- **파일**: `web/src/pages/AppStoreDetail.tsx`
- **기능**: 앱 상세 정보 + 설치 모달 (AppStore 페이지 내에서 호출되는 모달 컴포넌트)
  - 앱 아이콘, 이름, 설명(다국어), 버전, 카테고리, 포트 표시
  - 웹사이트/소스 코드 링크
  - 설치 상태 표시 (설치됨/미설치)
  - 설치 폼: 심플 모드 (환경변수 폼) / 고급 모드 (docker-compose.yml + .env 직접 편집) 탭 전환
  - 환경변수 타입별 입력: text, password (비밀번호 표시/숨기기 토글 + 자동 생성), port (숫자), select (드롭다운)
  - SSE 기반 설치 진행률 표시: 단계 인디케이터 (fetch → prepare → pull → start → done) + 실시간 로그 출력
  - 설치 에러 처리: 포트 충돌, 컨테이너 이름 충돌, 이미 설치됨 등 에러 코드별 메시지
  - Docker Compose YAML 미리보기 (접기/펼치기)
  - 앱 기능(features) 그리드 표시
  - README 마크다운 렌더링 (GitHub Alert 문법 지원, 이미지/링크 base URL 변환)
  - ESC 키로 닫기, 배경 클릭으로 닫기 (설치 중에는 비활성화)
- **Props**: `appId`, `open`, `onClose`, `onInstalled`
- **사용 API**: `api.getAppStoreApp(id)` (상세 로드), `POST /appstore/apps/{id}/install` (SSE 스트리밍 설치, fetch API 직접 사용)
- **사용 컴포넌트**: Button, Input (shadcn/ui), Marked (마크다운 렌더링)
- **내부 서브컴포넌트**: `RenderedReadme` (마크다운 → HTML 변환 + GitHub Alert 처리)

### Files
- **파일**: `web/src/pages/Files.tsx`
- **기능**: 서버 파일 관리자
  - 브레드크럼 경로 네비게이션 (클릭 시 경로 직접 입력 가능), 현재 경로는 URL `?path=`에 보존 — 뒤로가기가 상위 디렉토리로 올라갑니다
  - **두 가지 보기** (v0.66.0): 목록과 격자를 도구 모음에서 전환하며, 선택은 `localStorage`에 남습니다
    - **목록**: 이름 · 크기 · 수정일 · 소유자 · 그룹 · 권한. 이름/크기/수정일 열은 정렬 가능(디렉토리는 항상 위)
    - **격자**: 서버에서 축소한 실제 썸네일(JPEG/PNG/GIF, 그 외는 아이콘). 타일에 맞춰 잘리지 않게 축소하고, 레티나 화면은 384px를 요청합니다
  - 숨김 파일 토글, 화살표 키 이동, 드래그 앤 드롭 업로드
  - 파일 클릭 시 Monaco 에디터로 편집 (언어 자동 감지: 30+ 확장자 지원). 이미지는 미리보기, 그 밖의 바이너리는 다운로드로 안내 — 텍스트가 아닌 파일은 읽기 엔드포인트가 415로 거부합니다
  - 새 파일(기본 `untitled.txt`, 확장자 없으면 `.txt` 부여, 생성 후 편집기 열림), 새 폴더, 업로드(XHR + FormData, 진행률), 다운로드
  - **업로드 ▾**: `업로드` 버튼 오른쪽의 아이콘 버튼(`files.uploadOptions`) → 메뉴 `업로드 한도…` → `UploadLimitDialog`(`pages/files/components/`). 대화상자는 메뉴가 포커스를 버튼에 돌려준 뒤에 열리고, 닫으면 포커스가 그 버튼으로 돌아간다(Radix는 `DialogTrigger`에만 돌려주므로 대화상자가 열릴 때 포커스를 가졌던 요소를 기억한다). 이 서버가 받는 파일 하나의 최대 크기(`max_upload_size`, MB, 1–1024 — 서버가 그 밖의 값을 400 `INVALID_VALUE`로 거절하고, 기본값 1024가 최댓값이다)를 `NodeSettingField`(`components/NodeSettingField.tsx`, `min`·`max`)로 읽고 저장한다 — 대화상자를 열 때 읽고(닫혀 있으면 마운트되지 않는다), 읽기와 저장 모두 `?node=`의 서버로 간다. 힌트가 범위와 서버 이름(`useServerScope().currentName`, 모르면 "이 서버")을 말한다 — 대화상자가 그 서버를 말하는 범위 줄을 가리기 때문이다. 읽기 전에는 칸과 저장 버튼이 닫혀 있고, 읽기 실패는 `ListLoadState`(다시 시도)로 말한다. 저장 전에 `lib/settingValue.ts`의 `parseSettingNumber(raw, min, max?)`가 정수가 아니거나 범위 밖인 값을 거절하면 칸 옆에 이유를 달고(`aria-invalid`·`aria-describedby`) 요청을 보내지 않는다. 예전에는 설정 › 시스템 탭에 있었다.
  - **한도를 넘는 업로드**(`pages/files/uploadLimit.ts`): 묶음을 올리기 전에 지금 서버의 `max_upload_size`를 읽어(`getSettings`, `?node=`를 따른다; 실패하면 모르는 채로) 그보다 큰 파일은 보내지 않는다(`overLimit`). 서버의 상한은 multipart 틀까지 세므로 한도에 거의 맞는 파일은 여전히 서버가 판정한다 — 413 `FILE_TOO_LARGE`의 `details.limit_mb`가 거절한 한도다(예전 서버는 없음 → 읽어 둔 값). 거절된 파일은 묶음이 끝난 뒤 토스트 하나로 말한다(진행 대화상자가 모달이라 그동안 토스트 버튼을 누를 수 없고, 긴 묶음이면 4초 토스트가 먼저 사라졌다): `files.uploadLimit.tooLargeLimit`("{{name}}: 이 서버의 업로드 한도 {{limit}} MB보다 큽니다", 한도를 모르면 `tooLarge`)에 `한도 바꾸기` — 같은 대화상자를 열고, 닫힐 때는 토스트의 버튼이 없으므로 열기 전에 포커스를 업로드 옵션 버튼에 넘긴다. 한도가 이미 1024이거나 거절된 파일이 모두 1024 MB 이상이면(`limitCanRise`가 false) 대화상자가 한도를 낮추기만 할 수 있으므로 버튼 없이 `tooLargeCeiling`("…가장 큰 업로드 한도 1024 MB보다 큽니다. scp 같은 다른 방법으로 옮기세요.")을 띄운다. 서버 문장(영어)은 보이지 않는다
  - 이동 · 복사 대상은 폴더 브라우저로 고르고, 이름 변경 · 업로드 · 복사 모두 기존 파일을 덮어쓰지 않고 409로 거부합니다. 업로드가 409 `DESTINATION_EXISTS`를 받으면 바꿀지 묻고(`files.uploadExistsTitle`), 바꾸기를 고르면 같은 파일을 `overwrite=true`로 다시 보냅니다
  - 권한(chmod)과 소유자(chown) 편집, 선택 항목 압축(`.tar.gz` / `.zip`)과 제자리 해제
  - 삭제는 휴지통을 거치며(7일) 되돌릴 수 있고, 다중 삭제는 진행률·실제 취소·실패 항목 명시를 제공합니다
  - **컨텍스트 메뉴**: 행/카드/타일과 목록 영역 전체(빈 공간 포함). 터치에서는 길게 눌러 엽니다 (v0.66.0)
  - **모바일 레이아웃**: 폰에서는 표 대신 카드 목록, 격자는 2열
  - **(v0.21.0) 검색**: 현재 디렉토리 하위 재귀 이름 검색(결과 캡 + 데드라인, 잘림 플래그)
  - **여기서 터미널 열기**: 도구 모음의 링크(지금 폴더, `sm` 미만에서는 아이콘만이라 `aria-label`로 이름을 갖는다)와 폴더 행 메뉴(그 폴더, 파일 행에는 없다) → `/terminal?dir=<경로>`(`terminalDirHref`; 클러스터에서는 지금 서버를 단다, `useServerScope().href`)
- **사용 API**: `api.listFiles()`, `api.readFile()`, `api.writeFile()`, `api.createDir()`, `api.deletePath()`, `api.renamePath()`, `api.uploadFile()`, `api.downloadFile()`, `api.searchFiles(path, q, limit?)`, `api.copyPath(src, dst)`, `api.thumbnailUrl(path, size?)`, `api.chmodPath()`, `api.chownPath()`, `api.createArchive()`, `api.extractArchive()`, `api.listTrash()`, `api.restoreFromTrash()`, `api.purgeTrash()`
- **사용 컴포넌트**: Table, Dialog, ContextMenu, Checkbox, Button, Input, Label, Monaco Editor (shadcn/ui + @monaco-editor/react)

### CronJobs (예약 작업)
- **파일**: `web/src/pages/CronJobs.tsx`
- **기능**: 시스템 크론탭 관리
  - 작업 수 표시 (job 타입만 카운트)
  - "모든 항목 보기" 체크박스 (env, comment 타입도 표시)
  - 작업 테이블: 상태(활성/비활성 토글), 스케줄(코드 + 설명), 명령어, 유형(선택적), 액션
  - 작업 활성화/비활성화 토글
  - 작업 생성/편집 다이얼로그 (스케줄 입력 + 프리셋 5개 + 명령어 입력 + 실행 주기 미리보기)
  - 작업 삭제 확인 다이얼로그
  - 프리셋: 매분, 매시간, 매일, 매주, 매월
  - **(v0.21.0 영역) 즉시 실행(Run now)**: 행 액션에서 작업을 즉시 실행하고 출력/성공 여부를 다이얼로그로 표시 (`api.runCronJob(id)`)
  - **(v0.37.0)** 로딩 스켈레톤 / 인라인 에러 + Retry / 빈 상태 3분기 적용
- **사용 API**: `api.getCronJobs()`, `api.createCronJob()`, `api.updateCronJob()`, `api.deleteCronJob()`, `api.runCronJob(id)`
- **사용 컴포넌트**: Table, Dialog, Button, Input, Label (shadcn/ui)
- **로컬 함수**: describeSchedule()
- **로컬 인터페이스**: CronJob, SchedulePreset

### Logs
- **파일**: `web/src/pages/Logs.tsx`
- **기능**: 시스템/앱 로그 뷰어
  - 좌측 사이드바: 로그 소스 목록 (이름, 경로, 크기, 존재 여부, 커스텀 여부)
  - **주소의 소스 (`?source=<id>`)**: 처음 목록을 받을 때 `pickLogSource`(`web/src/lib/logSources.ts`)가 고른다 — 요청한 소스가 이 서버에 있으면 그것, 없거나 모르는 id면 첫 번째로 존재하는 소스(존재하지 않는 소스는 읽지 않는다). 화면의 소스가 바뀌면(선택·모바일 뒤로·선택된 커스텀 소스 삭제) `source`만 `replace`로 고치고 다른 질의값은 남긴다. 로그가 열린 채 `source` 없는 `/logs`로 오면(메뉴의 로그 링크) 화면의 소스를 `replace`로 다시 적고, 로그가 열려 있는 동안 주소에 다른 `?source=`가 와도 따라가지 않는다
  - **다른 기록** 링크 (소스 목록 아래, 목록이 비거나 실패해도 보임): 서비스(`/services`), 예약 작업(`/cron`), 감사 로그(`/settings?tab=audit`). 클러스터에서는 지금 서버를 단다(`useServerScope().href`) — 그 서버의 기록이다
  - 커스텀 로그 소스 추가/삭제 기능 (다이얼로그)
  - 줄 수 선택: 100 / 500 / 1000 / 5000
  - 실시간 스트리밍 모드 (WebSocket 직접 관리, useWebSocket 훅 미사용)
  - 자동 스크롤 토글
  - 로그 검색: Ctrl+F, 매치 하이라이팅, 이전/다음 매치 네비게이션
  - **구조화된 로그 파싱 (logParsers)**: auth.log, ufw.log, sfpanel.log에 대해 구조화된 컬럼 뷰 제공. 원시/파싱 뷰 토글.
  - 로그 레벨별 색상 구분 (error/warn/info/debug - 좌측 테두리 + 텍스트 색상)
  - 줄 번호 표시
  - 로그 다운로드 (Blob -> 링크 클릭)
  - 로그 지우기
  - 연결 상태 표시 (실시간 모드)
- **사용 API**: `api.getLogSources()`, `api.readLog(source, lines)`, `api.getToken()`, `api.addCustomLogSource()`, `api.deleteCustomLogSource()`
- **WebSocket**: 직접 관리 (`/ws/logs?source={source}&token={token}`)
- **사용 컴포넌트**: Button, Input, Dialog (shadcn/ui)
- **사용 유틸리티**: `hasParsedView()`, `getParser()`, `parseLogLines()` (`web/src/lib/logParsers.ts`)
- **로컬 함수**: formatFileSize(), highlightText()
- **로컬 인터페이스**: LogSource, LogResponse

### Processes
- **파일**: `web/src/pages/Processes.tsx`
- **기능**: 시스템 프로세스 관리자
  - 리소스 요약 카드 3개: CPU, 메모리, 스왑 (실시간 게이지)
  - 프로세스 검색 (이름/PID/사용자/명령어)
  - 정렬 선택: CPU / 메모리 / PID / 이름
  - 프로세스 테이블: PID, 이름(+명령어), 사용자, CPU%, MEM%, 상태 배지, 종료 버튼
  - 프로세스 종료 다이얼로그: SIGTERM(정상) / SIGKILL(강제) 선택. 보호 PID/패널 자식 프로세스는 서버가 403 거부(sysguard)
  - 15초 자동 갱신 (탭 비활성 시 일시정지), 대용량 목록 가상 스크롤(@tanstack/react-virtual)
  - **(v0.20.0) 트리 뷰 / renice / job-control 시그널**: 뷰 모드 토글(`list`/`tree` — PPID 기반 부모→자식 평탄화 DFS, 사이클 가드), 행에 parent PID·절대 RSS·nice 값 표시, **renice 컨트롤**(−20..19 클램프, 보호 PID 가드), 시그널 메뉴에 **STOP(일시정지)·CONT(재개)** 추가. 보호 PID/패널 자식 프로세스는 renice·신규 시그널 모두 서버가 거부.
- **사용 API**: `api.listProcesses()` (인자 없음 — 필터/정렬은 클라이언트), `api.killProcess(pid, signal)`, `api.reniceProcess(pid, nice)`
- **WebSocket**: `useWebSocket({ url: '/ws/metrics' })` - 시스템 메트릭 수신 (리소스 요약 카드용)
- **사용 컴포넌트**: Table, Dialog, Button, Input (shadcn/ui)

### Services
- **파일**: `web/src/pages/Services.tsx`
- **기능**: Systemd 서비스 관리
  - 서비스 수 표시, 검색(이름/설명), 상태 필터 탭 (all/running/failed/inactive)
  - 테이블(데스크톱)/카드(모바일): 이름, 설명, 상태(sub_state/active_state), 부팅(enabled/disabled/static/masked), 액션 드롭다운
  - 액션: 시작/중지/재시작, 활성화/비활성화, 로그 보기. 보호 유닛 중지·재시작·비활성화는 서버 403(sysguard)
  - 서버가 둘 이상인 클러스터에서는 행 메뉴의 `여러 서버에서 재시작…` → `/cluster/tasks/builtin%2Fservice-restart?nodes=<지금 서버>&input.service=<유닛>`(`useFleetRunHref`)
  - 로그 다이얼로그: journalctl 출력 + 의존성(required_by/requires/wanted_by) 패널
  - 15초 자동 갱신 (탭 비활성 시 일시정지)
- **사용 API**: `api.listServices()`, `api.startService()`, `api.stopService()`, `api.restartService()`, `api.enableService()`, `api.disableService()`, `api.getServiceLogs(name, lines)`, `api.getServiceDeps(name)`
- **사용 컴포넌트**: Table, Dialog, DropdownMenu, Button, Input (shadcn/ui)

### Network
- **탭 구조** (머리는 `Section`): `/network/interfaces`(기본) → NetworkInterfaces, `VPN` 메뉴 안에 `/network/wireguard` → NetworkWireGuard, `/network/tailscale` → NetworkTailscale

#### Network > NetworkInterfaces (`web/src/pages/network/NetworkInterfaces.tsx`)
- 인터페이스 카드: 물리/가상/루프백/Docker(접이식) 분류, 상태, IPv4/IPv6, MAC, 속도, 트래픽, 기본 게이트웨이 강조
- 설정 다이얼로그(DHCP/Static, IP, gateway4/6, DNS, MTU), DNS 인라인 편집, 라우팅 테이블, 본딩(생성 7모드/삭제), 플로팅 "적용"(netplan apply) + 경고
- **사용 API**: `api.getNetworkStatus()`(interfaces+routes+dns 집계), `api.configureInterface()`, `api.configureDNS()`, `api.applyNetworkConfig()`, `api.createBond()`, `api.deleteBond()`

#### Network > NetworkWireGuard (`web/src/pages/network/NetworkWireGuard.tsx`)
- 미설치 시 원클릭 설치 게이트; 인터페이스 카드(주소/DNS/공개키 복사/listen_port/피어), up/down 토글, 설정 CRUD + `.conf` 업로드, 키 마스킹(`********`) 저장 가드
- **(v0.28.0) 피어 관리**: 키페어 생성, **피어 추가**(주소/엔드포인트/DNS/keepalive 입력 → 클라이언트 키페어 생성, 클라이언트 config를 브라우저에서 조립 — 서버는 클라이언트 개인키 미저장), 피어 제거, 부팅 자동시작 토글. 추가 플로우는 클라이언트 config를 복사 가능한 텍스트 + **QR 코드**(`QRCodeSVG` from `qrcode.react`)로 렌더링하여 모바일 가져오기 지원.
- **사용 API**: `getWireGuardStatus/Interfaces`, `wireGuardInterfaceUp/Down`, `create/get/update/deleteWireGuardConfig`, `generateWireGuardKeypair()`, `addWireGuardPeer(name, peer)`, `removeWireGuardPeer(name, publicKey)`, `setWireGuardAutostart`

#### Network > NetworkTailscale (`web/src/pages/network/NetworkTailscale.tsx`)
- SSE 스트리밍 설치(게이트), 상태(NotInstalled/NeedsLogin/Running), Auth Key 또는 브라우저 인증 URL 자동 오픈, 자기 정보, Accept Routes/Advertise Exit Node 토글, Exit Node 선택, 버전+업데이트 체크, 피어 표, 연결/해제/로그아웃
- **사용 API**: `getTailscaleStatus`, `tailscaleUp/Down/Logout`, `getTailscalePeers`, `setTailscalePreferences`, `checkTailscaleUpdate`
- **사용 유틸리티**: `formatBytes()`

### Disk
- **기능**: 디스크 및 스토리지 관리. 탭마다 화면 하나(`pages/disk/*`)이고 제목과 탭 줄은 `Section`이 그린다
- **탭 순서**: `개요 · 사용량 · 파일시스템 · 스왑 · 네트워크 드라이브 · 구성 ▾`. 파티션 · LVM · RAID는 레지스트리에서 `fold: 'setup'`인 탭이라 탭 줄에는 `구성` 메뉴 하나로 모인다(주소는 그대로). 그중 하나가 열려 있으면 메뉴 버튼이 `구성: RAID`처럼 그 이름을 달고 켜진다(`aria-current="page"`). 펼친 메뉴 안에서도 열린 페이지의 항목은 굵게, 끝에 체크 표시를 단다(`aria-current`는 NavLink가 붙인다). 안드로이드 브리지는 `fold`를 보지 않고 여덟 탭을 이 순서대로 받는다
- **서브라우트 구성**:
  - `/disk/overview` (기본값) -> DiskOverview
  - `/disk/usage` -> DiskUsage
  - `/disk/filesystems` -> DiskFilesystems
  - `/disk/swap` -> DiskSwap
  - `/disk/network-shares` -> DiskNetworkShares
  - `/disk/partitions` -> DiskPartitions (`구성` 메뉴)
  - `/disk/lvm` -> DiskLVM (`구성` 메뉴)
  - `/disk/raid` -> DiskRAID (`구성` 메뉴)
- **사용 컴포넌트**: NavLink (react-router-dom), Lucide 아이콘
- **서브 컴포넌트 파일**:
  - `web/src/pages/disk/DiskOverview.tsx` — 디스크 개요 (블록 디바이스, SMART, I/O 통계, 디스크 사용량). **(v0.27.0)** SMART **셀프 테스트 실행 UI**(short/long, smartctl ETA 토스트) + 드라이브 **셀프 테스트 로그**(유형/상태/통과·실패/실행 시 power-on hours) 표시.
  - `web/src/pages/disk/DiskUsage.tsx` — 경로/깊이별 디스크 사용량 탐색기 (`/disk/usage`). `?path=<절대 경로>`는 그 폴더를 바로 연다(`usagePathFromQuery`, `lib/filesystems.ts`). 없거나 절대 경로가 아니면 `/`이고, `/`는 전체 스캔이 오래 걸릴 수 있어 누를 때만 스캔한다
  - `web/src/pages/disk/DiskPartitions.tsx` — 파티션 관리 (생성/삭제)
  - `web/src/pages/disk/DiskFilesystems.tsx` — 파일시스템 관리 (포맷/마운트/언마운트/리사이즈)
  - `web/src/pages/disk/DiskLVM.tsx` — LVM 관리 (PV/VG/LV 생성/삭제/리사이즈)
  - `web/src/pages/disk/DiskRAID.tsx` — RAID 관리 (생성/삭제/디스크 추가·제거)
  - `web/src/pages/disk/DiskSwap.tsx` — Swap 관리 (생성/삭제/리사이즈/스왑피니스 설정). Swappiness 카드 설명 아래 한 줄이 성능 튜닝의 메모리 범주도 이 값을 바꾼다고 말하고 `/tuning`으로 링크한다(`disk.swap.alsoInTuning`·`openTuning`)
- **사용 API**:
  - Overview: `api.getDiskOverview()`, `api.getDiskSmart()`, `api.getDiskIOStats()`, `api.getDiskUsage()`, `api.checkSmartmontools()`, `api.installSmartmontools()`
  - Partitions: `api.getPartitions()`, `api.createPartition()`, `api.deletePartition()`
  - Filesystems: `api.getFilesystems()`, `api.formatPartition()`, `api.mountFilesystem()`, `api.unmountFilesystem()`, `api.resizeFilesystem()`
  - LVM: `api.getLVMPVs()`, `api.getLVMVGs()`, `api.getLVMLVs()`, `api.createPV()`, `api.createVG()`, `api.createLV()`, `api.removePV()`, `api.removeVG()`, `api.removeLV()`, `api.resizeLV()`
  - RAID: `api.getRAIDArrays()`, `api.getRAIDDetail()`, `api.createRAID()`, `api.deleteRAID()`, `api.addRAIDDisk()`, `api.removeRAIDDisk()`
  - Swap: `api.getSwapInfo()`, `api.createSwap()`, `api.removeSwap()`, `api.setSwappiness()`, `api.checkSwapResize()`, `api.resizeSwap()`

### Firewall
- **기능**: 방화벽(UFW) 및 Fail2ban 침입 방지 시스템 관리. 탭마다 화면 하나(`pages/firewall/*`)이고 제목과 탭 줄은 `Section`이 그린다
  - 탭 구조: 방화벽 규칙, 열린 포트, 접속 차단, 컨테이너 포트 규칙 (포트 맵은 열린 포트 탭 — `/firewall/portmap`은 `/firewall/ports`로 리다이렉트; 방화벽 로그는 로그 화면의 `firewall` 소스 — `/firewall/logs`는 `/logs?source=firewall`로 리다이렉트)
  - **방화벽 규칙 탭** (`FirewallRules`): UFW 활성화/비활성화 토글, 규칙 목록 테이블 (번호/대상/동작/소스/코멘트/IPv6), 규칙 추가 다이얼로그 (action/port/protocol/from/to/comment), 규칙 삭제 확인 다이얼로그. 활성화·추가·삭제·편집이 잠금 방지 가드에 거부되면 `useLockoutGuard` 확인 창(클러스터 포트면 제목도 클러스터에서 끊길 수 있다는 문구이고 SSH 접근 기준 경고 문단은 빠진다); 편집의 "그래도 진행"은 새 규칙 추가와 이전 규칙 삭제 둘 다 `?force=true`
  - **열린 포트 탭** (`FirewallPorts`): `PortMapTable` 하나 — 포트/프로토콜/상태/주소/방화벽/컨테이너/프로세스(PID), 검색(포트·프로토콜·프로세스·PID·주소·컨테이너·스택, `filterPortRows`)과 프로토콜 필터, 컨테이너 링크는 `/docker/containers?container=<id>`. 주소를 말하지 않는 옛 노드의 줄은 주소 칸이 `—`. ufw가 관리하는 호스트(`manager`가 `ufw`이거나 없음)에서만 듣는 줄(`state === 'listening'`, `canAddRule`)마다 `규칙 추가` → `AddPortRuleDialog`(동작·출발지·메모; Docker가 리스너 없이 게시한 `bound` 줄은 컨테이너 포트 규칙 탭 몫이라 없음). 열 정렬은 없다 (잠금 방지 거부는 규칙 탭과 같은 `useLockoutGuard` 확인 창 — `details.cluster_ports`면 클러스터 포트 문구와 제목, 8006이면 Proxmox 문구, "그래도 진행"은 `?force=true`)
  - **접속 차단 탭** (`FirewallFail2ban`): Fail2ban 설치 상태 확인 및 원클릭 설치, jail 템플릿에서 생성, jail 목록 테이블 (이름/활성/차단수/총차단수), jail 상세 (설정값, 차단 IP 목록), jail 활성화/비활성화, jail 설정 편집, jail 삭제, IP 차단 해제
- **탭 구성**:
  - rules (기본값) -> FirewallRules
  - ports -> FirewallPorts
  - portmap -> `/firewall/ports`로 리다이렉트
  - fail2ban -> FirewallFail2ban
  - docker -> FirewallDocker
  - logs -> `/logs?source=firewall`로 리다이렉트
- **사용 API**: `api.getFirewallStatus()`, `api.enableFirewall()`, `api.disableFirewall()`, `api.getFirewallRules()`, `api.addFirewallRule()`, `api.deleteFirewallRule()`, `api.getPortMap()`, `api.getFail2banStatus()`, `api.installFail2ban()`, `api.getFail2banTemplates()`, `api.createFail2banJail()`, `api.deleteFail2banJail()`, `api.getFail2banJails()`, `api.getFail2banJailDetail()`, `api.updateFail2banJailConfig()`, `api.enableFail2banJail()`, `api.disableFail2banJail()`, `api.unbanFail2banIP()`
- **폰**: 규칙·게시된 포트·DOCKER-USER 규칙은 표 대신 `RowList`(두 줄: 무엇과 동작, 어디서와 메모; 단추는 옆에)
- **사용 컴포넌트**: Table, Dialog, Button, Input, Select (shadcn/ui)
- **서브 컴포넌트 파일**:
  - `web/src/pages/firewall/FirewallRules.tsx` — UFW 규칙 관리
  - `web/src/pages/firewall/FirewallPorts.tsx` — 열린 포트 (`PortMapTable` + 줄마다 규칙 추가)
  - `web/src/pages/firewall/AddPortRuleDialog.tsx` — 한 포트의 UFW 규칙 추가 대화상자 (`useLockoutGuard`)
  - `web/src/pages/firewall/FirewallFail2ban.tsx` — Fail2ban 관리
  - `web/src/pages/firewall/FirewallDocker.tsx` — 컨테이너 포트 규칙 (DOCKER-USER 체인) 관리

### Packages
- **파일**: `web/src/pages/Packages.tsx`
- **기능**: 시스템 패키지 관리
  - Docker 상태 카드: 설치 여부, 버전, 실행 상태, Compose 가용성 표시. 미설치 시 Docker 설치 버튼 (SSE 스트리밍 출력). Docker가 없으면 Docker 화면에도 같은 카드가 나온다(아래 Docker)
  - **개발 도구 카드**: Node.js(버전 관리 다이얼로그 — 설치/전환/삭제, LTS). Claude/Codex/Gemini는 터미널 페이지의 도구·계정 패널에서 설치·관리(v0.73.0 AI 코딩 페이지 → v0.76.0 터미널로 통합) — 카드의 터미널 링크는 클러스터에서 지금 서버를 단다(`useServerScope().href`)
  - 패키지 업데이트: 업데이트 확인, 전체/선택 업그레이드(SSE), 패키지 체크박스 선택. 서버가 둘 이상인 클러스터에서는 `여러 서버에서 업데이트…` → `/cluster/tasks/builtin%2Fpackage-update?nodes=<지금 서버>`
  - 패키지 검색/설치: 검색 결과에서 설치/제거 (설치 상태 표시). 서버가 둘 이상인 클러스터에서는 행마다(설치 여부와 상관없이) `여러 서버에 설치…` → `/cluster/tasks/builtin%2Fpackage-install?nodes=<지금 서버>&input.packages=<이름>`. 두 링크 모두 `useFleetRunHref`이고, 단일 서버나 지금 서버의 id·노드 목록을 아직 모를 때는 없다
  - 맨 아래 '다른 화면에서 설치하는 것' 카드가 다른 화면에서 설치하는 도구와 그 화면으로 가는 링크를 보인다. 링크는 메뉴처럼 지금 서버를 달고(`useServerScope().href`), 구성도(`/map`, nmap)만 서버 없는 주소다.
  - 작업 출력 다이얼로그: 설치/업그레이드/제거 진행 상황 실시간 표시
- **사용 API**: `api.getDockerStatus()`, `api.installDocker()`(SSE), `api.checkUpdates()`, `api.upgradePackages()`(SSE), `api.installPackage()`, `api.removePackage()`, `api.searchPackages()`, `getNodeStatus/getNodeVersions/switchNodeVersion/uninstallNodeVersion`, `install-node`(fetch SSE)
- **사용 컴포넌트**: Table, Dialog, Button, Input (shadcn/ui)

### 터미널 (v0.76.0: 터미널 + AI 코딩 통합)
- **파일**: `web/src/pages/Terminal.tsx`(페이지 셸), `web/src/pages/terminal/components/{SessionRail,SessionHeader,SessionPane,PtyPane,NewSessionDialog,LaunchOptions,ProfilePanel,TmuxBanner,ToolsSheet,TerminalSession}.tsx`, `web/src/pages/terminal/hooks/{useAISessions,usePtyTabs}.ts`, `web/src/lib/sessionRail.ts`, `web/src/lib/aiSessions.ts`
- **엔진**: 세션은 tmux 세션이다(`/api/v1/ai/sessions`, `/ws/ai/attach`) — 셸이 기본이고 Claude Code·Codex·Gemini CLI는 새 세션 대화상자의 "시작할 것" 옵션이다. PTY 엔진(`/ws/terminal`)은 tmux가 없거나 3.2 미만일 때의 **폴백**이고, tmux가 정상일 때도 도구·계정 패널 맨 아래 "tmux 없이 임시 셸 열기"로 열 수 있다. `/ai`는 `/terminal`로 리다이렉트된다(Android 앱·북마크).
- **레이아웃**: 왼쪽 레일(272px, 접으면 56px, `sfpanel_terminal_rail`) + 큰 패널. 레일은 `role="tablist" aria-orientation="vertical"`이고 행은 `role="tab"`(활성 행 `aria-selected=true`, 화살표·Home/End 이동). 세션은 **디렉터리(정확한 cwd)별로 묶고** 그룹은 안의 가장 오래된 세션 순(새 디렉터리는 아래에 추가), 그룹 안은 서버 순서(`lib/sessionRail.ts` `buildRail`). 맨 위에는 답이 필요한 세션을 모은 "기다려요 N"이 있다: 서버가 이유(`reason`)를 말한 `waiting`이고, `done`·`attention`·`error`는 아직 아무도 보지 않은 것만(`lib/aiSessions.ts` `moodOf`). 이유 없는 `waiting`(옛 서버)과 `quiet`는 짐작이라 세지 않는다. 폴더 순서는 옮기기 전에 정하고, 줄은 새 목록이 왔을 때만 옮기며, 보고 있는 세션은 자기 폴더에 남는다. N은 탭 제목의 `(N)`과 폰 배지와 같다. 종료된 세션은 폴더들 뒤에 "종료된 세션 N"으로 접혀 있다(기억하지 않음, 보고 있는 것이 그 안에 있으면 펼침). 기본 이름은 자기 폴더 묶음 안에서만 도구 이름으로 줄인다(`rowTitle`). `/terminal?session=<id>`는 그 세션을 연다 — 기억해 둔 세션을 먼저 붙이지 않고, 없으면 다른 것을 열지 않고 "이 세션은 이제 없어요"라고 한다. 주소의 `session`은 목록이 오고 어느 서버인지 확정된 뒤에 지운다. 임시(PTY) 그룹은 항상 마지막이며 탭이 있거나 폴백 모드일 때만 보인다 — 헤더에 수명("이 브라우저에서만 · 새로고침 후 5분")을 적고, 다시 연결할 수 있는 서버 PTY 세션(`GET /terminal/sessions`)을 그 아래 나열한다. 이 목록은 **두 모드 모두 마운트 때 한 번** 조회하고 이후 탭 수가 바뀔 때마다 다시 조회한다(이름 변경은 조회하지 않는다). tmux 모드에서도 조회하는 이유는 id 생성기다: `term-N`은 페이지 로드마다 0에서 다시 시작하는 모듈 상태인데 서버 세션은 그보다 오래(마지막 리더 이후 5분) 살아 있어서, 조회가 없으면 새 임시 셸이 `term-1`을 요구하고 서버는 이미 아는 id를 그 살아있는 셸로 돌려준다 — 이전 페이지 로드나 같은 계정의 다른 기기가 남긴 셸로 들어가게 된다. `usePtyTabs`의 `note`가 탭으로 만들지 않고 생성기만 그 id들 너머로 밀어 둔다. 행: 상태 점(`stateDotClass`, 활성 행은 펄스 없음, `motion-reduce:animate-none`) · 도구 글리프(`TOOL_META`) · 제목 · 프로파일 칩 · process 모드/우회 플래그/알 수 없음 마커 · 둘째 줄은 말할 것이 있을 때만(`railNote`: 입력 대기·도구 종료됨·종료됨 — 프롬프트에 있는 셸 세션은 정상이라 비운다). 활성 행은 도구색 2px 바. 우클릭·길게누르기 메뉴: 이름 변경·정보·다시 실행·다시 시작·목록에서 지우기·종료(PTY 행은 이름 변경·닫기).
- **활성 항목**: `sfpanel_terminal_active:<node>`에 `tmux:<id>` / `pty:<id>`로 저장(접두사 없는 옛 값은 **무시한다** — 옛 PTY 페이지는 방문자마다 첫 탭을 자동으로 만들었으므로 그 id는 운영자가 고른 세션이 아니고, 그대로 따르면 살아있는 tmux 세션을 두고 유령 임시 셸이 열렸다) → 없으면 `last_attached_at`이 최신인 살아있는 tmux 세션 → 첫 항목(`pickActive`). 서버 목록이 도착한 뒤에만 재정렬한다. 복원하는 값은 **`tmux:` 키뿐이다** — 활성 항목을 저장하는 효과가 `pty:` 키도 쓰지만, 임시 탭은 저장하지 않으므로 다음 로드에서 그 값은 더 이상 존재하지 않는 탭을 가리킨다. 페이지를 열 때 `tmux:`가 아닌 저장 값과 옛 `sfpanel_terminal_tabs:<node>` 목록은 **지운다**(옛 페이지에서 올라온 브라우저에 죽은 포인터를 남기지 않는다). 지우기가 유지되는 이유가 `parseActiveKey`가 그 값을 거부하는 것이다 — state로 들였다면 저장 효과가 곧바로 다시 썼을 것이다. 임시 탭은 **서버에 그 세션이 있거나 운영자가 이 페이지에서 방금 열었기 때문에만** 존재한다.
- **헤더**(`SessionHeader`): 클러스터 모드에서는 같은 줄 앞쪽(컴팩트 배치의 세션 버튼 뒤)에 서버 칩 `{currentName} ▾`(`ServerSwitcher`를 연다, 접근 이름 `서버 고르기: {이름}`, 줄 폭의 40%까지 줄여 쓴다) — 줄을 더하지 않으므로 터미널 줄 수는 그대로고, 서버마다 자기 세션이 있다. 글리프+제목(클릭 = 인라인 이름 변경), 데스크톱 메타 줄(계정 · 디렉터리 · 프로파일 · 실행 옵션 요약 · 우회 마커), 툴바(A−/A+ 8~24 `sfpanel_terminal_fontsize` — 숫자의 툴팁이 그 크기의 칸 수, 검색 Ctrl+Shift+F·⌘F, 지우기 Ctrl-L, 집중 `sfpanel_terminal_focus`), `user@host` 배지(tmux 세션은 `run_as`, PTY는 `GET /terminal/info`), `[data-session-menu]` 메뉴(레일 행과 같은 액션 + 좁은 폭에서는 검색·지우기, 그리고 닫히지 않는 글자 크기 줄 `− 14 +`와 칸 수). 검색 막대(`[data-terminal-search]`)는 패널 위 모서리에 **떠 있다** — 헤더의 줄이면 터미널 높이가 줄어 프로그램이 다시 그려지고, 검색이 연 기록 보기가 닫힌다. Enter는 더 오래된 쪽, Shift+Enter는 최신 쪽이고 `3/17`·"결과 없음"을 보여 준다. 터미널에 포커스가 있을 때 평범한 Ctrl+F는 프로그램의 키다(vim·less의 페이지 내림).
- **검색**(`lib/terminalSearch.ts`): 페이지는 활성 세션의 `__search(query, 'older'|'newer')`를 부르고 결과 수는 `sfpanel:terminal-search-results` 이벤트로 받는다. tmux 세션은 기록 보기의 사본에서 찾는다(websocket-spec §7 검색) — 사본이 없으면 화면에서만 찾고 `scope: 'screen'`으로 알린다. 크기 변경이 사본을 닫으면 250ms 뒤 같은 검색을 다시 한다(폰은 검색창이 키보드를 올린다). Android 앱의 검색 대화상자는 요소의 `__searchAddon.findNext/findPrevious`를 부르고 결과를 즉시 읽는다 — tmux 세션에서는 그 이름으로 세션의 검색을 내어 주고(`true`를 즉시 반환), 없으면 페이지가 토스트로 알린다.
- **집중**(`lib/terminalLayout.ts` `useTerminalFocus`): 데스크톱 헤더 버튼이 앱 사이드바를 터미널 페이지에서만 숨긴다. 헤더가 쓰고 `Layout`이 읽는 값이라 `localStorage` + 이벤트 저장소다.
- **글자 크기**(`lib/terminalFont.ts`): 8~24px. 두 손가락 핀치는 움직이는 동안 그린 것을 `scale`로 미리 보여 주고(`[data-font-preview]` "12px · 55칸") 손을 뗄 때 한 번 적용한다 — 크기마다 격자가 달라 리사이즈가 가기 때문이다. 세션은 `sfpanel:terminal-font-size`로 크기를, `sfpanel:terminal-grid`로 격자를 페이지에 알린다.
- **보고 있음과 재연결**(`TerminalSession.tsx`): tmux 세션이고 서버가 `attach_visible`이라고 하면 `{"type":"visible","on":…}`을 보낸다 — 보이는 동안 20초마다, 끝날 때 한 번. 보고 있음 = 페이지가 보이고, 손가락 기기이거나 최근 2분 안에 키·포인터·휠 입력이 있었음. 네트워크가 돌아오거나(`online`) 페이지가 다시 보일 때 소켓이 열려 있지 않거나 페이지가 75초 넘게 멈춰 있었으면 바로 다시 붙는다(자동 재시도가 끝난 뒤에도). 작성창에 쓰던 글은 `sessionStorage` `sfpanel_terminal_drafts:<노드>`에 세션별로 남고 보내면 지워진다.
- **컴팩트 배치**(`lib/terminalLayout.ts` `useTerminalCompact`: 폭 768px 미만 **또는 `pointer: coarse`** — 가로로 든 폰과 태블릿도 포함. 폭만 보던 때는 두 사이드바가 남아 터미널이 42칸·30칸이었다): 앱 사이드바는 숨고(`Layout`), 레일은 왼쪽 `Sheet` 드로어(헤더의 "세션" 버튼, 배지 = "기다려요"의 수, 맨 아래에 대시보드 링크와 `메뉴` 버튼 — 이 배치의 나가는 길은 이 둘이다. `메뉴`는 드로어를 닫고 MoreMenu를 `fromTerminal`로 연다(`LayoutOutletContext.openMore`): 하단 막대를 숨긴 터미널이라 그 막대의 다른 탭(대시보드·Docker·로그)이 서랍 맨 위에 온다). 레일 `<aside>`는 항상 `[data-ai-workspace]`의 첫 자식이지만 컴팩트 배치에서는 **비어 있다** — Android `panel.js`가 compact 모드에서 첫 자식을 숨기고, `[role=tab][aria-selected=true]`가 드로어가 닫혀 있는 동안 없어야 하기 때문. 입력 영역(`TerminalInput`, 아래)은 컴팩트 배치에서만 마운트된다.
- **입력 영역**(`TerminalInput`, 루트 `[data-terminal-input][data-mobile-terminal-bar]` — 뒤의 속성은 Android 앱 0.1.6 이하의 `panel.js`가 숨기는 것이라 그 앱들은 자기 키 줄만 계속 보인다): **작성창**(`[data-terminal-composer]`)과 **키 한 줄**(`[data-terminal-keys]`). 작성창은 진짜 `<textarea>`(16px, 1~5줄)라 한글 조합·받아쓰기·자동 완성·길게 눌러 붙여넣기가 OS 그대로다. Enter는 줄바꿈, 보내기 버튼(하드웨어 키보드는 Ctrl/⌘+Enter)이 보낸다: 세션의 `__latest()`(복사 모드에서는 글이 그 모드의 키가 된다) → `term.paste(text)`(프로그램이 요청했으면 브래킷 붙여넣기) → 40ms 뒤 `\r`. "보내기에 Enter 포함"(`sfpanel_terminal_send_enter`, 기본 켬)을 끄면 넣기만 하고, 빈 채로 보내면 `\r`만 간다. 초안은 세션별로 남고(페이지 수명), 보낸 글은 `+` 시트의 최근 목록(`sfpanel_terminal_recent:<node>`, 20개)에서 다시 넣는다. `+` 시트에는 그 밖에 **첨부**·**스니펫**·**키 편집**이 있다(아래). 루트 요소의 `__compose(text)`는 초안에 글을 붙이고 포커스를 준다(앱의 "붙여넣고 편집"). 키 줄은 8칸 — 키 7개와 묶음 전환(`1/3`, 줄을 옆으로 쓸어도 넘어감) — 이고 묶음은 세션이 돌리는 것에 따른다(`lib/terminalKeysets.ts`: claude·codex·gemini는 `Esc ⇧Tab ↑ ↓ ⏎ ^C /` · `1 2 3 ← → ⇧← Tab` · `Ctrl Alt Shift PgUp PgDn Home End` — `⇧←`(Shift+←, `ESC[1;2D`)는 tmux 안의 Codex가 대기 중인 질문에 답하거나 대기 메시지를 고칠 때 받는 키로, Shift와 ←가 다른 묶음에 있어 한 키로 둔다, 셸은 `Esc Tab Ctrl ↑ ↓ ← →` · `^C ^D ^Z ^R | ~ /` · `Home End PgUp PgDn Shift Alt -`). 수식키는 한 번 탭이면 다음 키 하나, 두 번이면 잠금(`data-locked`), 세 번이면 끔이고 화면 키보드로 친 글자에도 걸린다(`MODIFIERS_EVENT`). 화살표는 길게 누르면 반복한다. 키 누름은 포커스를 옮기지 않는다 — 키보드가 작성창이나 터미널에 그대로 남는다. 터미널에 직접 치던 글자가 아직 조합 중이면 — 화면 키보드의 한글 한 음절은 다음 음절이 시작될 때까지 조합 중이고, xterm은 조합이 끝나야 그 글자를 보낸다 — 입력칸 밖에서 오는 것(키 줄의 키, 빈 작성창의 `\r`, 앱의 키, `term.paste`)보다 그 글자가 먼저 간다: 세션 소켓의 바꿔 둔 `send`와 `term.paste`가 `TerminalSession`의 `settleTyping`을 부르고, 이것이 조합 글자를 그대로 소켓에 보낸 뒤(`onData`를 거치지 않는다 — 키 줄에서 걸어 둔 수식키는 뒤에 누른 키의 것이다) 입력칸에서 그 글자만 지우고(키보드가 조합을 버린다) `compositionend`를 알린다(xterm이 커서 위에 그리던 조합 글자를 거둔다). 입력칸을 통째로 비우면 안 된다 — xterm은 조합이 시작된 위치부터 조금 뒤에 읽으므로, 그 전에 다음 글자가 들어오면 위치를 거꾸로 읽어 그 글자를 두 번 보낸다. 터치 기기(`pointer: coarse`)에서는 터미널이 저절로 포커스를 갖지 않고(`lib/terminalLayout.ts` `focusesUnasked` — 세션을 열거나 다시 연결될 때의 `term.focus()`를 건너뛴다) 눌렀을 때만 갖는다. 화면 키보드를 내리면(같은 폭에서 visual viewport가 120px 넘게 커짐, `keyboardDismissed`) 터미널·작성창의 포커스를 놓는다: 포커스를 쥔 입력칸은 Android WebView에서 페이지 어디를 눌러도 키보드를 다시 올린다 — 키 줄의 키 포함. 창 높이 480px 이하(`short:`)에서는 작성창과 키 줄이 번갈아 보인다(키 줄의 "작성" 버튼 ↔ 작성창의 "키 보기"). 예전 둘째 줄(기록 위로/아래로·최신 출력)은 없어졌고, 최신 출력으로 가는 길은 터미널 위의 ↓ 버튼(`[data-history-latest]`)이다: 기록 보기가 열렸을 때, 임시 셸의 xterm 버퍼가 뒤로 가 있을 때, pane이 tmux 복사 모드로 알려졌을 때(scrollback 응답의 `copy_mode`; 응답을 못 받았으면 모르는 상태라 보여 준다) 뜬다.
- **첨부**(`GET /ai/tools`의 `session_uploads`가 `true`인 tmux 세션에서만): 파일을 세션이 도는 노드에 올리고(`api.uploadAISessionFile` → `POST /ai/sessions/:id/upload`) 돌아온 **절대 경로**를 글로 넣는다 — 터미널은 글만 나르므로, 클립보드의 스크린샷은 다른 기계의 CLI에 붙여넣을 수 없다. 끝난(`ended`) 세션에는 내놓지 않는다 — 경로를 받을 프로그램이 없다. 길은 넷: `+` 시트의 "사진·파일 첨부"(`[data-terminal-attach]`, 여러 개), 작성창에 이미지 붙여넣기, 터미널에 이미지 붙여넣기(`onPasteCapture` — xterm의 붙여넣기보다 먼저), 터미널에 파일 끌어놓기(`[data-terminal-drop]` 표시). 앞의 둘은 초안에, 뒤의 둘은 터미널에 바로 `term.paste()`로 들어가고 Enter는 보내지 않는다. `lib/terminalAttach.ts`: `carriedFiles`는 **글이 함께 실린 붙여넣기는 건드리지 않는다**(스프레드시트에서 복사한 칸은 자기 그림과 함께 온다 — 그건 글 붙여넣기다). 끌어놓기는 다르다: 글이 함께 실려도 파일은 모두 올린다(리눅스 파일 관리자는 경로를 글로도 넘긴다), `attachedText`는 경로마다 뒤에 공백을, 앞 단어에 붙지 않게 필요하면 앞에도 공백을 둔다. 경로는 올린 세션의 것이다: 올리는 사이 다른 세션으로 옮겼으면 원래 세션의 초안에 넣거나(작성창), 알림으로 경로를 보여 준다(터미널). 거절(`FILE_TOO_LARGE` 등)은 파일 이름과 함께 알리고 초안은 그대로 둔다.
- **스니펫·키 구성**(`hooks/useTerminalPrefs.ts` — `GET /ai/prefs`, 항상 `local: true`로 **접속한 노드**에 묻는다. 받기 전이나 실패하면 스니펫 없음·기본 키. 저장은 값 전체를 바꾸므로 **패널이 가진 값에서 출발**한다: 패널이 한 번 응답하기 전에는 아무것도 저장하지 않고(패널이 재시작하는 사이 열린 페이지의 빈 목록에 하나를 더해 저장하면 나머지가 지워진다 — 저장 전에 다시 묻고, 못 물으면 저장을 거절한다), 변경은 한 번에 하나씩 앞 응답을 받아 이어서 한다(`changeSnippets(list => next)` — 응답 전에 두 번 누른 삭제가 서로를 되돌리지 않게). 불러오지 못한 동안 시트는 그 사실을 말하고, 키 편집은 열리지 않는다): 스니펫은 세션 종류(`agent`·`shell`)별로 보이고, `+` 시트에서 "지금 쓴 글 저장" 또는 최근 목록 옆의 저장 버튼으로 넣는다(`lib/terminalPrefs.ts`의 `snippetBody`가 줄바꿈을 정리하고 `snippetRefusal`이 패널과 같은 한도 — 100개, 2000자, 중복 — 를 미리 본다). 누르면 초안에 들어가고(`[data-snippet]`), 서버가 둘 이상인 클러스터에서는 셸 스니펫(프롬프트 스니펫은 아님)마다 `여러 서버에서 실행` → `/cluster/tasks/builtin%2Fcommand?nodes=<지금 서버>&input.command=<본문>`(`useFleetRunHref`; 여러 줄 본문은 실행 설정의 여러 줄 상자에 줄을 지킨 채 들어가고, `input.*`는 읽은 뒤 주소에서 빠진다), 지우면 **시트 안에** "되돌리기"(마지막에 지운 하나를 제자리에)가 남는다 — 시트가 열린 동안 시트 밖(알림창의 버튼 포함)은 누를 수 없다. 키 구성은 `KeysEditor`(`[data-keys-editor]`, `+` 시트의 "키 편집"): AI 도구·셸 탭, 쪽마다 7칸, 키를 누르면 앞으로/뒤로(쪽 끝에서는 옆 쪽으로)/삭제, `+` 칸이 고르기 영역(`[data-keys-picker]` — 카탈로그 `KEY_CATALOG`: 기본·이동·조합키·Ctrl+문자 26개, 그리고 "직접 만들기": 입력할 글 + 키에 보일 글자 + 입력 뒤 Enter)을 연다. 저장할 때만 `PUT /ai/prefs/keysets`; 기본과 같은 구성은 **아무것도 저장하지 않는다**(나중 버전의 더 나은 기본이 닿도록). 저장 형식은 `StoredKey = {id} | {label, text, enter?}`이고 `barKey()`가 그리는 키로 바꾼다 — 모르는 id는 `null`(나중 패널이 저장한 키는 빼고 그린다), `ctrl-<글자>`는 `^X`. 운영자 키는 한 글자면 여느 키처럼(조합키 적용) 가고, 더 길거나 Enter가 붙으면 작성창과 같은 길(`onSubmit`: 최신 화면 → 붙여넣기 → Enter)로 간다. 4자를 넘는 이름은 작은 글씨로 두 줄(`LONG_LABEL`), 7키가 안 되는 쪽은 빈 칸을 두어 쪽 전환 칸이 늘 끝에 있다.
- **새 세션 대화상자**(`NewSessionDialog`): 실행 계정 → **시작할 것**(셸 · Claude · Codex · Gemini, 셸이 첫 항목·첫 사용 기본값, 이후는 `sfpanel_ai_last:<node>` 프리필) → 프로파일(Claude·Codex) → 실행 옵션(Claude·Codex) → 작업 디렉터리 → 이름. 어느 필드에서든 Enter로 제출("세션 열기"). 미설치 도구는 비활성 + "도구·계정에서 설치" 링크.
- **도구·계정 패널**(`ToolsSheet`, 오른쪽 Sheet): 실행 계정 선택, tmux 상태(정상/설치/너무 오래됨/systemd 없음 — `TmuxBanner`), 도구별 카드(버전·최신·설치/업데이트 SSE·로그인 상태·`ProfilePanel`), 맨 아래 임시 셸 링크와 그 아래 **임시 셸 자동 종료**(`terminal_timeout`, 분, 0–1440(24시간), 0 = 닫지 않음 — 서버가 그 밖의 값을 400 `INVALID_VALUE`로 거절하고, 칸도 보내기 전에 거절한다. `NodeSettingField`, 시트를 열 때 `?node=`의 서버에서 읽고 그 서버에 저장한다. 터미널에는 서버를 말하는 범위 줄이 없어서 힌트가 범위와 서버 이름을 말한다. 이 값이 거두는 것은 임시 셸(PTY)뿐이고 tmux 세션은 아니어서 임시 셸 옆에 있다; 예전에는 설정 › 시스템 탭에 있었다). 레일 하단 버튼, 대화상자의 설치 링크, `<html data-ai-tools-open>`(Android)으로 열리며 속성과 상태는 `MutationObserver`로 양방향 동기화. 도구 카드 아래 한 줄이 Node.js를 말한다: 도구 상태의 계정(`tools.account`)이 `root`면 "root 계정의 AI 도구가 쓰는 Node.js 버전은 [패키지]에서 바꿉니다" — 패키지 화면이 바꾸는 것은 root의 nvm(`/root/.nvm`)이다 — 그 밖의 계정이면 링크 없이 "이 계정의 AI 도구는 이 계정의 nvm(~/.nvm)을 씁니다" — 시스템 npm이 없으면 그 계정의 Codex·Gemini는 자기 `~/.nvm`으로 설치된다(`ai.accountNpmCommand`; 계정 홈으로 이어지는 npm은 시스템 npm으로 치지 않는다 — 패키지 화면은 `/usr/local/bin/npm`을 root의 nvm에 잇는다). 패키지 링크를 따라가면 시트를 닫는다 — 속성은 페이지보다 오래 살아서, 남겨 두면 다음 터미널 방문에 시트가 열린 채였다.
- **폴백 모드**(`tools.tmux.supported === false`): 패널 위 배너(브라우저에만 남는다는 문장 + tmux 설치 버튼), 레일에는 임시 그룹만, "새 임시 세션"이 PTY 탭(`usePtyTabs`, `term-N` — 저장하지 않는다)을 연다. 이 모드에서는 탭 목록을 `GET /terminal/sessions`에서 **유도한다**: 처음 성공한 목록을 탭으로 받아들여(`usePtyTabs`의 `adopt`) 새로고침 후에도 운영자의 셸이 그대로 돌아온다. 처음 한 번만이다 — 탭을 닫아도 서버 PTY는 5분간 살아있어서 이후 목록에 계속 나오는데, 다시 받아들이면 방금 닫은 탭이 되살아나 '다시 연결' 대신 탭으로 돌아온다. 목록 조회가 실패하면 탭을 그대로 둔다(만들지도, 지우지도 않는다). 설치가 끝나면 재조회로 tmux 모드로 돌아온다.
- **디자인**: 레일·헤더·패널 프레임은 터미널 자체 팔레트 토큰(`--console*`, Tokyo Night Day/Night — `TerminalSession`의 xterm 테마와 같은 값)으로 칠해 콘솔 하나로 읽힌다. 도구색은 글리프와 활성 바에만.
- **사용 API**: `api.getAITools/getAIDirs/getAISessions/createAISession/renameAISession/rerunAISession/restartAISession/deleteAISession`, `api.getAIProfiles/createAIProfile/deleteAIProfile`, `api.uploadAISessionFile`, `api.getTerminalPrefs/putTerminalSnippets/putTerminalKeysets`, `/ai/tools/:tool/{install,update}-stream`(fetch SSE), `api.installPackage('tmux')`, `api.getTerminalSessions/getTerminalInfo`, `api.buildWsUrl('/ws/ai/attach' | '/ws/terminal', {session_id})`
- **`lib/sessionRail.ts`**: `buildRail`·`pickActive`·`findItem`·`railNote`·`activeKey`·`parseActiveKey`(vitest). **`lib/aiSessions.ts`**: 그대로(바로 아래 헬퍼 항목 참고).
- **실행 옵션 기억**: (노드, 도구, 디렉터리)별 `localStorage`(`sfpanel_ai_launch:<node>:<tool>:<cwd>` — `launchKey`)라서 같은 폴더를 같은 도구로 다시 열면 지난번처럼 시작한다. 아무것도 고르지 않았으면 키를 지운다 — '옵션 없이'도 기억해야 한다. 도구나 계정이 바뀌면 다시 읽고 고른 값을 버리며(Claude의 `acceptEdits`는 Codex의 승인 정책이 아니고 root Claude의 우회는 서버가 거절한다), 디렉터리 변경은 섹션을 건드리지 않은 동안만 다시 읽는다(`untouchedPrefill` — 타이핑 중에 고른 옵션을 지우지 않는다). 읽은 값이 깨졌거나 프라이빗 모드에서 throw하면 '없음'으로 — 옵션이 대화상자를 열지 못하게 만들 수는 없고 서버가 다시 검증한다. 하나도 고르지 않은 요청은 `launch`를 **아예 보내지 않는다**.
- **`lib/aiSessions.ts` 헬퍼**: `supportsLaunch`·`LAUNCH_CATALOGUE`(도구별 실행 옵션 카탈로그 — 서버의 `claudePermissionModes`/`codexApprovalPolicies`/`codexSandboxModes`를 그대로 거울처럼 들고 있는 정적 표다. 호스트에 따라 달라지지 않으므로 `GET /ai/tools`의 필드가 아니며, 대화상자 앞에 왕복을 하나 더 두지 않는다) · `dangerousBlocked(tool, runAs)`(Claude + root — CLI 자신이 거부한다) · `dangerousFlagFor(tool)`(그 CLI가 쓰는 우회 플래그 이름 — 탭 마커 툴팁과 번역기 없는 요약이 쓴다) · `launchSummary`(접힌 섹션과 정보 toast가 쓰는 한 줄. 빈 문자열 = 고른 것이 없음이며, 그것이 `launch`를 보낼지까지 결정한다) · `validateExtra`(추가 인자 8개·64자·문자 집합 — 결과가 아니라 어긋난 규칙 이름을 돌려준다) · `validateModel`(모델 이름 한 토큰 — 서버 `launchModelRe`의 쌍둥이) · `parseLaunch(raw)`(기억된 옵션을 읽어 들이는 곳. 객체가 아닌 것은 전부 '없음'이다 — 특히 저장된 `null`은 `JSON.parse`가 실패가 아니라 **값**으로 돌려주므로, 그대로 두면 바로 다음 줄의 필드 접근이 효과 안에서 throw해 대화상자가 빈 화면이 됐다) · `launchKey(node, tool, cwd)` · `supportsProfiles`(프로파일을 지원하는 도구) · `loginCommandFor`(Codex `codex login` / Claude `/login`) · `relativeSince`(`Intl.RelativeTimeFormat`, 값이 없으면 빈 문자열, 미래 값은 과거로 클램프 — `last_used_at`은 호스트가 쓴 행이라 브라우저 시계가 뒤처지면 `0초 후`로 보였다) · `defaultTitle(tool, cwd)` · `aiErrorMessage`(서버 에러 코드를 i18n 키로 매핑 — `INVALID_PATH`(`cwd:` 이유는 그대로 전달)·`INVALID_ACCOUNT`·`INVALID_TOOL`·`AI_SESSION_LIMIT`·`TMUX_MISSING`·`AI_SESSION_STATE`·`AI_LAUNCH_ROOT_DANGER`(서버 문장은 영문이고 플래그를 들지만, 고치는 방법은 계정 선택기라 그 언어로 다시 쓴다)·`AI_PROFILE_EXISTS`·`AI_PROFILE_IN_USE`, 그 외 코드는 서버 메시지를 그대로) · `profileErrorMessage(err, t, surface)`(프로파일 경로 전용 래퍼: `surface === 'create'`일 때만 이름 형식 거절 `INVALID_BODY`를 `ai.profiles.errors.name`으로 바꾸고 나머지는 `aiErrorMessage`에 넘긴다 — 그 거절만 서버 메시지가 영문 규칙 문장이라 한국어 운영자가 읽을 수 없고, 동시에 운영자가 고칠 수 있는 유일한 거절이다. `delete`도 기본 프로파일에 같은 코드로 답하므로 코드만으로는 구분할 수 없어 호출 지점이 표면을 넘긴다)
- **사용 컴포넌트**: Sheet, ContextMenu, DropdownMenu, Select, Dialog, Input, Label, Button, Checkbox, OutputDialog, ConfirmDialog, TerminalInput

> **갱신 노트**: Settings는 **탭형 셸 + 코드 분할 탭 패널**이고, 두 모드 모두 같은 **6개 탭**이다. 탭은 주소가 정한다(`?tab=`, 없으면 `account`) — `lib/settingsTabs.ts`의 `SETTINGS_TABS`·`settingsTab`. 범위 스위치는 없고, 페이지는 범위 문구를 그리지 않는다 — 클러스터 모드에서 각 탭이 어디에 저장되는지는 화면 위 한 줄(`ScopeBar`)이 `settingsTabScope`로 말한다.
>
> | `?tab=` | 이름 (ko / en) | 패널 | 저장되는 곳 (`settingsTabScope`) | 범위 줄 |
> |---|---|---|---|---|
> | `account` (생략) | 계정 / Account | `settings/Security.tsx` | `fleet` — FSM 복제 admin 행 | `모든 서버 공통` |
> | `browser` | 언어·테마 / Language & Theme | `settings/General.tsx` | `browser` — 이 브라우저 | `이 브라우저에만 저장됩니다` |
> | `system` | 업데이트·백업 / Updates & Backups | `settings/Maintenance.tsx`(`clusterEnabled`) + `settings/MovedSettings.tsx` | `server` | `{이름}에만 저장됩니다` |
> | `https` | HTTPS 인증서 / HTTPS Certificate | `settings/TLSCertificate.tsx` | `server` | 〃 |
> | `alerts` | 알림 / Alerts | `settings/AlertSettings.tsx` | `mixed` — 연결은 클러스터에 하나, 규칙·채널은 복제되지 않는 로컬 표 | 〃 (`savedMixed`) |
> | `audit` | 감사 로그 / Audit Log | `settings/Audit.tsx` | `server` | 〃 |
>
> - **주소의 서버**: 클러스터 모드에서 `server` 탭은 `?node=<id>`를 단다(접속 중인 서버도 자기 id, `scopeKind` → `savedServer`라 셸이 replace로 붙인다). 계정·언어·테마 탭은 달지 않는다 — 탭을 바꾸면 `tab` 말고 다른 질의값은 그대로 두되, `server`가 아닌 탭으로 갈 때는 `node`를 지운다(고른 서버는 저장소에 남아 다음 `server` 탭에서 다시 붙는다). 단일 서버는 어느 탭에도 달지 않는다.
> - **옛 `?scope=node` 주소 호환**: `?scope=node` → `?tab=system`, `?scope=node&tab=X` → `?tab=X`, 다른 `scope` 값은 지우기만 한다. 다른 질의값(`node` 포함)은 순서대로 남는다(`settingsRedirect`). 모든 훅 뒤에서 `<Navigate replace>`로 옮기므로 기록이 늘지 않는다. 셸의 `node` 다시 붙이기와 같은 커밋에 돌 수 있으나, `scopeKind`가 `?scope=node`를 이미 `savedServer`로 읽어 어느 쪽이 먼저든 `{ tab, node }`로 모인다(질의값 순서만 다를 수 있다).
> - 열린 탭만 마운트한다. 탭 줄은 폰에서 옆으로 스크롤하고 탭은 줄지 않는다(`shrink-0`). 스크롤 막대를 숨긴 줄이라, 열린 탭(`[role="tab"][aria-selected="true"]`)을 탭이 바뀔 때와 옛 주소를 옮긴 뒤에 `scrollIntoView({ block: 'nearest', inline: 'nearest' })`로 보이게 한다 — 링크로 연 알림·감사 로그 탭이 폰에서 가장자리 밖에 잘려 있지 않게(`SubNavTabs`와 같다). 탭 아래의 간격은 `TabsContent`가 한 번 준다 — 패널은 위 여백을 두지 않는다. `/cluster/status` 읽기와 그 오류 상자는 `Maintenance`의 `clusterEnabled` 때문에 남아 있다.
> - **General** (`settings/General.tsx`, browser 탭): 언어 변경(i18n.changeLanguage), **(v0.53.0) 테마 선택**(라이트/다크/시스템 — `lib/theme.ts` `setThemePref`), Tauri면 연결된 서버 해제.
> - **Security** (`settings/Security.tsx`, account 탭): 비밀번호 변경, 2FA 설정(QR `QRCodeSVG` from `qrcode.react`)·검증·비활성화(비활성화 시 `usePrompt`로 **비밀번호 + 현재 TOTP 코드** 입력 — `api.disable2FA(password, totpCode)`), **2FA 복구 코드** 생성/재생성·잔여 개수 표시(`api.get2FARecoveryStatus()`, `api.regenerate2FARecoveryCodes()`). (v0.34.0/v0.36.0/v0.38.0)
> - **Maintenance** (`settings/Maintenance.tsx`, system 탭 상단): 시스템 정보, 패널 업데이트(SSE — 클러스터 모드면 제목·확인 창에 업데이트할 노드 이름, 스트림 전 거부는 코드로 번역(`CLUSTER_QUORUM`은 서버 이유를 함께), `200 {status:'up_to_date'}`는 최신 안내, `complete`도 `error`도 없이 끝난 스트림과 중계의 `event: error`는 오류로, 완료 뒤 `lib/restart.ts`의 `waitForNodeBack`이 고른 노드가 다른 버전으로 답할 때까지 기다림), 백업 다운로드/복원(클러스터 모드면 `getClusterNodes()`로 고른 노드의 종류를 판정 — 에이전트는 `restoreAgentNote` 안내만 보이고 Raft 확인·매니저 백업 경고는 묻지 않음; 업로드 복원과 예약 백업 복원이 같은 클러스터 확인을 묻고 `waitForNodeBack`으로 고른 노드를 기다림; 업로드 복원 거부는 `errorFromResponse`로 코드 번역), **예약 백업 스케줄 폼 + 즉시 실행 + 아카이브 목록(다운로드/삭제)** (v0.26.0). `clusterEnabled` prop 수신.
> - **MovedSettings** (`settings/MovedSettings.tsx`, system 탭 하단, 한 릴리스 동안만): `옮긴 설정` 구역(`<section aria-labelledby>`)에 문장 셋, 각 문장이 그곳으로 가는 링크 — 성능 튜닝 → `/tuning`, 세션 타임아웃 → `/terminal`(도구·계정의 ‘임시 셸 자동 종료’, 문장이 새 이름을 말한다), 파일 업로드 한도 → `/files`(업로드 ▾). 링크는 `useServerScope().href()`를 거쳐 클러스터에서는 이 탭의 서버(`?node=`)를 단다 — 세 화면 모두 서버 화면이다. 이 탭에 있던 `Performance` 패널은 없어졌다.
> - **TLSCertificate** (`settings/TLSCertificate.tsx`, https 탭): `?node=`의 서버 것. `components/InstallCertificate.tsx`(받기 단추, `lib/device.ts`가 가린 이 기기의 순서, 접힌 다른 기기들)가 먼저고, 두 인증서의 지문·만료·이름은 ‘자세히’ 안에 있다. ‘이 서버가 보내는 인증서’라는 이름은 Android 앱의 안내문이 가리키므로 바꾸면 앱 문구도 바꾼다. 읽는 중·HTTP·프록시 뒤(이 화면은 https인데 패널은 아님)·직접 넣은 인증서에 각각 할 말이 있다.
> - **Alerts** (`settings/AlertSettings.tsx`, alerts 탭): 알림 받을 곳과 직접 만든 규칙 (아래 별도 섹션).
> - **Audit** (`settings/Audit.tsx`, audit 탭): 감사 로그 뷰어(데스크톱 테이블 + **모바일 카드 폴백**, v0.35.0).

### Settings
- **파일**: `web/src/pages/Settings.tsx`
- **기능**: 계정 및 시스템 설정
  - 언어 변경 (English / 한국어) - i18n.changeLanguage()
  - 비밀번호 변경 (현재 비밀번호 + 새 비밀번호 + 확인)
  - 2FA 관리: 설정 시작 -> QR 코드(qrcode.react 클라이언트 렌더링) + 시크릿 키 표시 -> 6자리 코드 인증 -> 활성화/비활성화(비밀번호 재확인)
  - 시스템 정보 표시 (버전, 호스트명, OS, 커널, 가동시간)
  - **버전 표시**: `api.getSystemInfo()`의 `data.version` 필드에서 가져옴 (`v${data.version}` 형식)
  - 알림 설정 섹션 (AlertSettings 컴포넌트 내장)
- **사용 API**: `api.getSettings()`, `api.updateSettings()`, `api.changePassword()`, `api.setup2FA()`, `api.verify2FA()`, `api.getSystemInfo()`
- **사용 컴포넌트**: Button, Input, Label (shadcn/ui)
- **내부 서브컴포넌트**: `AlertSettings` (`web/src/pages/settings/AlertSettings.tsx`)

### Tuning (`/tuning`, 시스템 탭)
- **파일**: `web/src/pages/Tuning.tsx`
- **자리**: 시스템 메뉴 항목의 다섯째 탭 `성능 튜닝`(레지스트리 `ownTitle` — 브라우저 탭 제목과 대시보드 바로가기에 제 이름). 예전에는 설정 › 시스템 탭 아래에 제목 없이 있었다. 다른 시스템 탭처럼 화면 낭독기만 읽는 `<h2>`(`layout.nav.tuning`)가 있고, 상태를 읽는 중이거나 읽지 못했을 때도 남는다. i18n 키는 여전히 `settings.tuning.*`.
- **스왑 상호 링크**: `vm.swappiness` 행과 `swap_on_zvol` 권고가 `디스크 › 스왑 열기`(`settings.tuning.openSwap`)로 `/disk/swap`에 링크하고, 디스크 › 스왑의 Swappiness 카드가 `/tuning`으로 되돌아 링크한다. 두 링크 모두 `useServerScope().href`로 만들어 클러스터에서는 보고 있는 서버의 `?node=`를 단다.
- **기능**: 시스템 커널 파라미터 최적화 관리
  - 시스템 스펙 표시 (CPU 코어 수, RAM 용량, 커널 버전)
  - 전체 최적화 진행률 바 + 적용 카운트 (applied / total_params)
  - 전체 적용 / 기본값 복원 버튼
  - 카테고리별 최적화 카드 (network, memory, filesystem, security)
    - 카테고리 헤더: 아이콘, 이름, 설명, 적용 상태 (optimized 필/카운트), 개별 적용 버튼
    - 카테고리 펼치기: 혜택(benefit) + 주의사항(caution) 안내, 파라미터 목록 (key, 현재값 → 추천값, 적용 상태)
  - 안전 롤백 메커니즘: 적용 후 자동 카운트다운 (60초), 카운트다운 내 "유지" 확인 필요, 미확인 시 서버에서 자동 롤백
  - 롤백 카운트다운 배너 (진행률 바 + 확인 버튼)
- **사용 API**: `api.getTuningStatus()`, `api.applyTuning(categories?)`, `api.confirmTuning()`, `api.resetTuning()`
- **사용 컴포넌트**: Button (shadcn/ui)
- **사용 유틸리티**: `formatBytes()` (`web/src/lib/utils.ts`)
- **타입**: `TuningStatus`, `TuningCategory` (`web/src/types/api.ts`)

### Settings > AlertSettings
- **파일**: `web/src/pages/settings/AlertSettings.tsx`, 부품은 `settings/alerts/`
- **알림 받을 곳** (`ConnectionCard.tsx`): 패널이 스스로 보내는 알림의 연결. 모든 서버에 하나라서 API는 늘 `local: true`로, 고른 서버와 상관없이 접속한 매니저에게 묻는다(`/alerts/connection`).
  - 연결 전 (`ConnectionSetup.tsx`): 서비스를 고르고(`ChoiceStrip`) 단계를 밟는다(`Steps.tsx`: 끝난 단계는 결과 한 줄, 다음 단계는 제목만. 단계가 열리면 초점이 그 제목으로 간다). Telegram은 토큰 확인 → 대화방 → 시험 메시지. 대화방은 `useChatSearch.ts`가 3초마다, 그리고 화면이 다시 보일 때 바로 찾는다(2분까지, 숨은 화면에서는 쉼). 하나뿐이면 저절로 고르고, 다른 프로그램이 봇의 메시지를 읽고 있으면(`busy`) ID를 직접 넣는 칸을 연다. 거절은 고칠 단계에 적는다(`refusal`). 보내기 전에 실제 메시지의 모양과 무엇이 나가는지를 보인다(`MessageExample.tsx`).
  - 연결 뒤 (`ConnectionView.tsx`): 받는 곳, 보내는 서버, 마지막으로 보낸 때, 나가지 않는 이유, 종류별 스위치(`kindGroups` — 끈 것의 목록 `off`를 보내며 이 화면이 모르는 종류는 그대로 둔다), 끝남 기준, 언어, 링크 주소, 알릴 수 없는 것(`silence`). 스위치는 바로 움직이고 저장은 누른 순서대로 하나씩 간다. 막 이은 뒤에는 메시지의 링크가 열리는지 먼저 묻고, 안 열리면 이유와 인증서 설치를 보인다(`OpenHelp.tsx`).
  - 토큰과 웹훅 주소는 `SecretInput`(가림, `new-password`)에 넣기만 한다. 답에는 끝 네 글자뿐이라 화면에 다시 나오지 않는다.
- **직접 만든 규칙** (`OwnRules.tsx`): 고른 서버의 것(`?node=`). 규칙(`RulesSection`) → 규칙이 보내는 곳(`ChannelsSection`) → 접힌 ‘이 규칙들이 보낸 기록’(`HistorySection`, 열 때 읽음). 둘 다 비어 있으면 한 줄과 [규칙 만들기]뿐이고, 누르면 채널 양식, 채널이 생기면 규칙 양식이 열린다. 읽지 못한 목록은 비었다고 하지 않고 다시 시도와 함께 그린다(`useReadList.ts`).
- **API 호출**: `getAlertConnection`·`putAlertConnection`·`patchAlertConnection`·`deleteAlertConnection`·`testAlertConnection`·`findTelegramChats`, `getAlertChannels`·`getAlertRules`·`getAlertHistory`와 그 CRUD

---

## 공용 컴포넌트

| 컴포넌트 | 파일 | 용도 |
|----------|------|------|
| Layout | `web/src/components/Layout.tsx` | 인증된 페이지의 공통 레이아웃. 좌측 `Sidebar` + 우측 메인 콘텐츠(Outlet) + 모바일 하단 막대·더보기. 화면은 `<main>` 안의 `data-view` 상자에 그린다. 다른 화면으로 가면(`viewKey` — 메뉴 항목, 또는 탭 줄에 없는 화면) 스크롤을 맨 위로 돌리고 그 상자가 8px 아래에서 올라오며 나타난다(`lib/motion.ts` `enterView`, 220ms `cubic-bezier(0.2, 0, 0, 1)`) — `<main>`이 스크롤 상자라 화면이 바뀌어도 남아서, 전에는 반쯤 내린 화면에서 연 화면이 반쯤 내려간 채 시작했다. 첫 로드, 같은 메뉴 항목 안의 탭, 터미널은 바로 그리고, 동작 줄이기 설정에서는 모두 바로 그린다. 모드를 아직 모르는 첫 방문에는 `SidebarSkeleton`으로 자리를 잡는다. 사이드바 접기 상태 localStorage 영속화. 서버 범위(`useServerScopeState`)를 소유해 `ServerScopeContext`로 내려 준다. 메인 콘텐츠 맨 위에 `ScopeBar`를 둔다. 터미널에는 그 줄이 없으므로, 노드 목록에 없는 서버(`missing`)가 새로 생기면 `찾을 수 없는 서버 · {이름}` 토스트를 한 번 띄운다. 바닥 버전 링크에 넘기는 값: 단일 서버는 업데이트가 있으면 `업데이트` → `/settings?tab=system`, 클러스터는 `useClusterUpdateCount`가 0보다 크면 `업데이트 n대` → `/cluster/overview`, 그 밖에는 업데이트·백업 탭(`/settings?tab=system` — 클러스터에서는 사이드바가 `href`로 지금 서버를 단다). 탭 제목은 `documentTitle`로 `${화면} · SFPanel`이고, 클러스터 모드에서 주소가 서버를 다는 화면(`carriesNode` — 범위가 `server`인 메뉴 항목과, 설정의 업데이트·백업·HTTPS 인증서·알림·감사 로그 탭)만 `${화면} · ${서버} · SFPanel`이다. `/cluster/*`·`/map`, 설정의 계정·언어·테마 탭은 서버를 달지 않는다. 서버 이름은 `selectedNodeName(scope.nodes, scope.selected, scope.localId)`(고른 서버, 없으면 접속 중인 서버)로 렌더 때 계산하고, 노드 목록이 오기 전이나 목록에 그 서버가 없으면(목록 503 포함) 뺀다 — 서버 고르기 버튼의 대체 이름(호스트명·id)은 제목에 쓰지 않는다. 터미널 화면에서는 제목을 바꿀 때 페이지의 `(n) ` 대기 수 접두사를 남긴다(`keepTitlePrefix` — 이름은 노드 목록과 함께 늦게 온다). Outlet context(`LayoutOutletContext`): `overview`(대시보드·앱스토어가 다시 쓰는 `/system/overview`), `clusterEnabled`(마지막 `/cluster/status` 답, localStorage에서 시작), `clusterStatus`(이번 로드의 최신 답), `openMore`(폰의 더보기 서랍을 연다 — 터미널은 `fromTerminal`로). `sfpanel:node-changed`를 들으면 페이지를 다시 마운트하고 `/system/overview`를 다시 받는다. Android 앱이 읽는 `window.__sfpanel`을 게시하고 지운다 — 탭 제목보다 먼저 놓인다(아래 "Android 앱 브리지" 절). 구석의 상자(`data-corner`)에 새 버전 알림·클러스터 업데이트·접어 둔 명령의 조각을 쌓는다 — 화면 아래 오른쪽, 터미널에서는 머리 아래 오른쪽(그 발치에는 입력 영역이 있다; 검색 상자가 열려 있으면 그 아래). 아래쪽에 떠 있는 동안 화면은 그만큼 더 내려가므로(`index.css`) 그 자리의 버튼에 닿을 수 있다. |
| Sidebar | `web/src/components/Sidebar.tsx` | 두 모드 모두 한 열 사이드바(240px, 접으면 68px). 바탕과의 경계선은 없다(흰 면과 회색 바탕의 밝기 차이가 경계). 열린 항목 뒤의 옅은 파랑은 항목마다 그리지 않고 하나(`data-nav-pill`)가 열린 항목으로 미끄러진다(`useActiveThumb`, 세로만; 240ms). 열린 항목은 색 말고도 굵은 글자·굵은 아이콘 획으로 구분된다. 행 높이는 36px — 클러스터의 15개 항목이 768px 창에서 스크롤 없이 다 보여야 한다. 맨 위 로고(`/dashboard`), 그 아래 서버 머리, `<nav aria-label="주 메뉴">`, 바닥 한 줄. 메뉴는 레지스트리(`navFor`) 순서 그대로 — 서버 묶음 9개 → 클러스터면 머리글 `모든 서버` + 실행 현황·구성도·그룹 작업·모니터링 에이전트·클러스터, 단일 서버면 구분선 + 구성도·클러스터 → 구분선 → 설정(클러스터 15개, 단일 서버 12개). 활성은 `navOwner`(탭 포함)로 정한다. 링크는 레지스트리의 주소이되, 클러스터 모드에서 서버 화면으로 가는 링크(로고·메뉴·바닥 버전 링크, 그리고 서버 화면의 탭 줄 `SubNavTabs`·Docker 탭)는 지금 서버를 단다(`useServerScope().href` → `menuHref`: `?node=<id>`, 접속 중인 서버는 자기 id). 그래서 열린 항목·탭을 다시 눌러도 기록이 늘지 않고(주소가 같으면 replace), 새 탭으로 열어도 같은 서버다. `모든 서버` 화면·설정(계정)·단일 서버·서버 id를 아직 모를 때의 링크와 안드로이드 브리지의 경로는 레지스트리 주소 그대로다. 서버 머리: 클러스터면 `ServerSwitcher`를 여는 버튼(상태 표시 + 이름, 아래 줄에 역할 `매니저`/`에이전트 (그룹 X)`·`접속 중`, 꺼진 서버가 있으면 `n대 꺼짐`; 이름은 `currentName` — 목록 이름, 없으면 호스트명, 없으면 id), 단일 서버면 버튼 없이 호스트명. 버튼의 접근 이름은 `서버 고르기: {이름}`이고, 아래 줄의 역할·`접속 중`·`n대 꺼짐`은 `aria-describedby`로 설명이 된다(접어서 그 줄이 그려지지 않아도 남는다). 접으면 상태 표시와 이름 앞 두 글자. 바닥: 버전 링크(`v{버전}` + 업데이트 배지, 누르면 `update.to` 아니면 `versionTo`; 접어도 `aria-label`에 배지 문구) · GitHub · 후원 · 접기 · 로그아웃. 버전은 Layout이 서버를 바꿀 때마다 다시 받는 `/system/overview`의 것이라 열린 서버의 버전이다. |
| ServerSwitcher | `web/src/components/server/ServerSwitcher.tsx` | 감싼 요소(트리거)로 서버 목록을 연다 — 데스크톱은 팝오버(`ui/popover`), 폰(`useIsMobile`)은 vaul 시트(제목 `서버 고르기`). 열 때마다 노드 목록을 다시 받고(`reloadNodes`), 고르면 `switchTo`(보던 화면에 머물고 주소를 replace, `모든 서버` 화면에서만 `/dashboard?node=`) 후 닫는다. |
| ServerList | `web/src/components/server/ServerList.tsx` | 서버 고르기 목록. 검색창은 늘 보이고(`서버 검색`), `treeSections`로 매니저 → 에이전트 그룹 이름순 → 그룹 없음, 에이전트가 있을 때만 구역 머리. 행은 `aria-pressed` 버튼: 상태 표시, 이름, 상태 낱말(온라인은 화면 낭독기에만), 2대 이상이면 `리더`, 접속 중인 서버는 `접속 중`. 검색창은 `SearchField`. 목록이 비었으면 가져오는 중(`로딩 중…`) 또는 못 가져옴(`서버 목록을 가져올 수 없음`), 검색에 맞는 서버가 없을 때만 `일치하는 서버가 없습니다.`; 목록을 못 받은 동안 마지막 목록 위에도 같은 경고를 둔다. |
| ScopeBar | `web/src/components/server/ScopeBar.tsx` | 클러스터 모드에서 화면 위 한 줄(`data-scope-bar`). 그 화면이 무엇에 작동하는지(`scopeKind`)를 쓴다 — 서버 화면: `ServerSwitcher`를 여는 버튼 `서버 {이름} · {역할} ▾`(역할은 사이드바 머리와 같은 `serverRole`), 접속 중인 서버가 아니면 주황 테두리(`data-remote="true"`), 접속 중인 서버면 회색 줄 위의 흰 알약. 줄 아래 경계선은 없다. 모든 서버 화면: `모든 서버 · n대 중 m대 온라인`(목록 전에는 `모든 서버`). 설정: 열린 탭이 저장되는 곳(`settingsTabScope`) — 계정 `모든 서버 공통`, 언어·테마 `이 브라우저에만 저장됩니다`, 나머지 넷 `{이름}에만 저장됩니다`. 노드 목록에 없는 서버로 열렸으면(`missing`) 늘 자리에 있는 `role="status"` 안에 `찾을 수 없는 서버 · {이름}`을 쓰고, 다른 서버를 고르거나 다른 서버를 가리키는 주소가 오면 지운다. 단일 서버·`/terminal`·메뉴 항목이 없는 주소에는 그리지 않고, 안드로이드 앱 안에서는 그린다. 메인의 안쪽 여백을 음수 여백으로 덮어 가장자리까지 닿고, 데스크톱(md 이상)에서만 sticky다 — sticky는 스크롤 상자의 안쪽 여백 안에서 붙으므로 위치는 `top-0`이 아니라 `-top-8`. |
| Section | `web/src/components/Section.tsx` | 모든 화면(터미널·없는 주소 제외)을 감싸 머리를 그리는 경로 없는 라우트. 위 "화면의 머리" |
| PageHeader | `web/src/components/PageHeader.tsx` | 머리의 모양: 한 줄(폰·터치 44px, 마우스 36px)에 뒤로 가기(있으면)·제목 `<h1>`·`PageActions`가 들어올 자리, 그 아래 탭이 둘 이상이면 `SubNavTabs`. 부제는 없다. Props: `title`, `back?`, `tabs?`, `tabsLabel?` |
| PageActions | `web/src/components/PageActions.tsx` | 화면이 할 수 있는 것을 제목 줄 끝으로 넘기는 포털. Props: `main?`, `menu?`(⋯ 메뉴의 항목들, 버튼 이름 `다른 동작`). 둘 다 없거나 머리가 없으면 아무것도 그리지 않는다 |
| SubNavTabs | `web/src/components/SubNavTabs.tsx` | 주소가 탭인 화면의 탭 줄. `PageHeader`가 레지스트리의 탭으로 그린다. 모양은 모든 탭 줄이 같이 쓰는 `components/ui/tab-strip.ts`(옅은 채움 띠 + 열린 탭 뒤로 미끄러지는 손잡이 하나 `data-tab-thumb`, 탭은 폰 40px·768px 이상 32px)이고, 띠는 탭만큼만 넓고 어디서나 한 줄이다. 아이콘은 768px부터 보인다(폰에서는 이름이 자리를 쓴다). 링크는 사이드바와 같이 `href`로 지금 서버를 단다. `label`을 주면 그 이름의 `<nav>`가 된다. 다른 탭 주소의 앞부분인 탭(`/map`)은 자기 주소에서만 켜진다(`NavLink end`). `fold`(`setup`·`vpn`·`resources`)가 같은 항목들은 첫 항목 자리의 버튼 하나(`layout.tabs.<fold>` + `▾`)로 모이고, 누르면 메뉴(radix `DropdownMenu`, 항목은 `NavLink`)로 열린다. 그중 하나가 열린 화면이면 버튼이 `리소스: 이미지`처럼(`layout.tabs.foldCurrent`) 그 이름을 달고 켜지며 `aria-current="page"`를 단다. 탭 줄은 스크롤 막대를 숨기므로, 주소가 바뀔 때 `aria-current="page"`인 탭(접힌 메뉴 버튼 포함)을 화면 안으로 스크롤한다 — 가장자리의 흐림(32px)에 걸리지 않게 `scroll-mx-10`만큼 안쪽으로 |
| SearchField | `web/src/components/SearchField.tsx` | 목록을 거르는 칸은 모두 이것이다(`type="search"`, 폰 키보드의 `검색` 키, 맞춤법·자동 대문자 없음, 폰 44px). 글자가 있으면 끝에 지우기 버튼(`common.clearSearch`)이 나오고, 누르면 비우고 칸에 포커스를 돌려준다. Props: `value`, `onChange(글자)`, `label`, `placeholder?`(없으면 `label`), 나머지는 `<input>`의 것 |
| RowList / Row | `web/src/components/RowList.tsx` | 어느 폭에서나 행으로 읽히는 목록. 좁으면 두 줄(이름과 값, 그 아래 설명), 목록 자신이 672px 이상이면 한 줄(컨테이너 질의라 반쪽 폭의 카드도 맞는다). `to`면 행이 링크, `onClick`이면 버튼이고 `actions`는 언제나 그 옆에 선다 — 안에 들어가지 않는다. `tone="danger"`는 설명과 값을 빨강으로, `"muted"`는 흐리게 |
| ListLoadState / StaleListNote | `web/src/components/ListLoadState.tsx` | 첫 읽기의 뼈대·오류(+다시 시도)와, 다시 읽지 못해 두고 있는 목록 위의 한 줄(`새로 받지 못했어요`, 3분이 지났으면 몇 분 전 값인지, 이유, [다시 시도]). 갱신 실패를 토스트로 알리지 않는다 |
| NewVersionChip | `web/src/components/NewVersionChip.tsx` | 패널이 새 버전으로 바뀌었는데 저장하지 않은 글이 있어 탭이 스스로 새로고침하지 못할 때 구석에 뜨는 조각과 [새로고침]. 아래 "빌드"의 PWA |
| MetricsCard | `web/src/components/MetricsCard.tsx` | 메트릭 표시 카드. 아이콘 + 제목 + 값 + 프로그레스 바(80% 초과 빨강, 60% 초과 노랑, 그 외 파랑). |
| MetricsChart | `web/src/components/MetricsChart.tsx` | CPU/메모리 시계열 차트. uPlot 사용. CPU(파랑) + Memory(초록) 이중 라인. Y축 0-100%. |
| ContainerShell | `web/src/components/ContainerShell.tsx` | Docker 컨테이너 셸 접속. xterm.js + WebSocket(`/ws/docker/containers/{id}/exec`). 키 입력 전송, 리사이즈 이벤트 전송. |
| ContainerLogs | `web/src/components/ContainerLogs.tsx` | Docker 컨테이너 로그 스트리밍. xterm.js(읽기 전용) + WebSocket(`/ws/docker/containers/{id}/logs`). 검색(SearchAddon), 로그 다운로드 기능. |
| ComposeEditor | `web/src/components/ComposeEditor.tsx` | YAML/텍스트 에디터. Monaco Editor 래퍼. 높이 400px, vs-dark 테마, 미니맵 비활성화, 자동 레이아웃. Props: `value`, `onChange`, `language`(기본값 'yaml'). |
| DockerHubSearch | `web/src/components/DockerHubSearch.tsx` | Docker Hub 이미지 검색 자동완성. 디바운싱된 검색으로 드롭다운에 결과 표시 (이름, 설명, 별점, 공식 여부). Props: `value`, `onChange`, `placeholder`. |
| DockerPrune | `web/src/components/DockerPrune.tsx` | Docker 리소스 정리 다이얼로그. 컨테이너/이미지/볼륨/네트워크 선택적 또는 전체 정리. 정리 결과(삭제 수, 회수 용량) 토스트 표시. Props: `open`, `onOpenChange`. |
| InstallCertificate | `web/src/components/InstallCertificate.tsx` | 패널의 CA를 이 기기에 설치하기: 받기 단추, 이 기기의 순서(`lib/device.ts`), 접힌 다른 기기들. HTTPS 인증서 탭과 알림 연결 카드가 같이 쓴다. `local`이면 고른 서버가 아니라 접속한 패널의 것 |
| SecretInput | `web/src/components/SecretInput.tsx` | 다른 서비스의 비밀을 넣는 칸: 가리고, 눈 단추로 본다. `autocomplete="new-password"` — 브라우저는 비밀번호 칸의 `off`를 무시하고 패널의 비밀번호를 채워 넣는다 |
| ConfirmDialog | `web/src/components/ConfirmDialog.tsx` | (v0.32.0) 네이티브 `window.confirm` 대체. `ConfirmProvider`(앱 루트 `App.tsx`에 1개 마운트) + `useConfirm()` 훅이 `confirm(opts) => Promise<boolean>`를 반환. `ConfirmOptions`: `title`, `description?`, `confirmLabel?`, `cancelLabel?`, `danger?`(빨강 확인 버튼). ~22개 호출 지점(cluster/disk/docker/files/alerts/security/backup/tuning/audit/WireGuard/compose healthcheck)에서 사용. |
| PromptDialog | `web/src/components/PromptDialog.tsx` | (v0.36.0) 네이티브 `window.prompt` 대체. `PromptProvider`(`App.tsx` 마운트) + `usePrompt()` 훅이 `prompt(opts) => Promise<string \| null>`를 반환. `PromptOptions`: `title`, `description?`, `placeholder?`, `defaultValue?`, `password?`(마스킹 입력), `confirmLabel?`, `cancelLabel?`. disable-2FA 재인증·appstore 고급 설치 재인증 등 파괴/인증 플로우에서 사용. |
| TypeToConfirmDialog | `web/src/components/TypeToConfirmDialog.tsx` | (v0.30.0) 비가역 작업 게이트. 정확한 이름(디바이스/배열/클러스터명)을 입력해야 파괴 버튼이 활성화. Props: `open`, `onOpenChange`, `title`, `description?`, `confirmPhrase`(입력해야 할 정확한 문자열), `confirmLabel`, `loading?`, `onConfirm`. 적용: 디스크 포맷, 파티션 삭제, RAID 배열 삭제, 클러스터 disband. |
| Skeleton | `web/src/components/ui/skeleton.tsx` | (v0.33.0) 로딩 스켈레톤 플레이스홀더. `bg-accent animate-pulse rounded-md` div 래퍼. `className` props로 형태 지정. 목록 페이지 첫 로드 시에만 표시(백그라운드 갱신 시 미표시). |
| BottomNav / MoreMenu | `web/src/components/BottomNav.tsx`, `MoreMenu.tsx` | 모바일 셸 네비게이션 — md 미만에서 사이드바 대신 하단 탭 바 + "더보기" 서랍. 열린 탭 위의 막대는 하나(`data-tab-bar`)가 열린 탭으로 미끄러지고, 탭에 없는 화면(더보기의 화면)에서는 보이지 않는다. 탭을 누르면 아이콘이 0.84로 줄었다 돌아온다(동작 줄이기에서는 그대로). 홈 표시줄 여백(`pb-safe`)은 탭이 놓인 56px 줄 아래, 막대에 더한다(줄 안에 두면 iPhone에서 아이콘이 5px로 줄었다). 막대의 높이는 `--foot`이 말한다("디자인 패턴"의 발치). 클러스터 모드에서 서랍 위쪽은 지금 서버 버튼(상태 표시 · `currentName` · 온라인이 아니면 상태 · 역할 `serverRole`)이고, 누르면 그 자리에 `ServerList`가 펼쳐진다 — 서버 고르기와 같은 목록(매니저, 그다음 그룹별 에이전트; 리더·`접속 중` 표시)과 처음부터 보이는 검색칸. 서랍을 열 때마다 노드 목록을 다시 받는다(`reloadNodes`). 그 아래 메뉴는 하단 막대의 4개를 뺀 항목(`moreMenuGroups`)이다: 클러스터면 서버 화면들을 그 서버의 이름(`currentName`) 머리 아래, 그다음 `모든 서버` 머리 아래 실행 현황·구성도·그룹 작업·모니터링 에이전트·클러스터, 구분선 뒤 설정; 단일 서버면 머리 없이 한 격자. 터미널에서 열면(`fromTerminal`, 세션 드로어의 `메뉴`) 터미널이 숨긴 하단 막대의 다른 탭(대시보드·Docker·로그)이 메뉴 맨 위에 온다. 맨 아래 로그아웃. `모든 서버` 화면에서 고르면 `/dashboard?node=`로 가면서 서랍을 닫는다(`switchTo`가 `true`를 돌려준다); 서버 화면에서 고르면 화면도 서랍도 그대로다. 하단 탭은 그 화면이 속한 메뉴 항목(`navOwner`)을 켠다 — `/running`은 대시보드, `/appstore`는 Docker(주소 앞부분 비교로는 둘 다 아무것도 켜지 않았다). 하단 탭·서랍 타일의 링크는 사이드바와 같이 `href`로 지금 서버를 단다 |
| ErrorBoundary | `web/src/components/ErrorBoundary.tsx` | 전역 렌더 오류 경계 — 페이지 크래시를 지역화된 오류 화면으로 격리 |
| ComposeLogs | `web/src/components/ComposeLogs.tsx` | 스택 실시간 로그 스트리밍 (`/ws/docker/compose/:project/logs`, `service` 필터) — DockerStacks에서 사용 |
| TerminalInput | `web/src/pages/terminal/components/TerminalInput.tsx` | 컴팩트 배치의 입력 영역: 작성창과 세션 종류별 키 한 줄 (v0.53.0의 `MobileTerminalBar`를 대체). 자기 높이를 `--foot`에 적어 토스트가 그 위에 서고, 보내지 않은 글이 있으면 페이지를 붙든다(`holdPage('message')`). `+` 시트에 첨부·스니펫·최근·키 편집. 서버가 둘 이상인 클러스터에서 셸 스니펫에 `여러 서버에서 실행`(`builtin/command`, `input.command=<본문>`) |
| KeysEditor | `web/src/pages/terminal/components/KeysEditor.tsx` | 키 줄 구성 편집 시트: 종류별 쪽·키의 순서, 카탈로그 키와 운영자 키 |
| GitImportForm | `web/src/components/compose/GitImportForm.tsx` | GitHub repo에서 compose 파일 임포트 폼 (`api.importFromGit`) |
| DiffSheet (+DiffCategoryList/DiffServiceRow/DiffSummaryHeader) | `web/src/components/compose/DiffSheet.tsx` 외 | 스택 업데이트 변경 미리보기 슬라이드오버 (check-updates 결과 렌더) |
| HealthcheckComposerDialog | `web/src/components/compose/HealthcheckComposerDialog.tsx` | 서비스별 healthcheck 설정 컴포저 (적용/제거/테스트) |
| PortMapTable | `web/src/components/portmap/PortMapTable.tsx` | 포트 맵 통합 테이블 (UFW+Docker+프로세스+주소; 검색·프로토콜 필터는 `portRows.ts`, 줄 끝 동작은 `rowAction`; 모바일 카드 폴백 포함) |
| MigrateStackDialog | `web/src/pages/docker/components/MigrateStackDialog.tsx` | (v0.46.0) 노드 간 스택 마이그레이션 다이얼로그 — 데이터+이미지 전송, v0.50.0 사전 점검 게이트, v0.51.0 전송 속도 제한 |

> **횡단 UI 패턴 (v0.33.0~v0.37.0)**
> - **로딩/에러/빈 상태 3분기**: 목록 페이지가 **로딩**(Skeleton), **로드 실패**(인라인 빨강 에러 블록 + 메시지 + Retry 버튼), **실제 빈 상태**(empty state)를 구분한다. 이전엔 삼켜진 fetch 에러가 빈 목록과 동일하게 보였다. 적용 페이지: docker 컨테이너/이미지/볼륨/네트워크, services, processes, cron, firewall rules. Skeleton은 첫 로드에만 표시.
> - **모바일 카드 폴백 (v0.35.0)**: 넓은 데이터 테이블이 작은 화면에서 가로 오버플로 대신 라벨/값 스택 카드로 접힌다. 데스크톱 테이블은 `hidden md:table`(또는 `hidden md:block`), 카드 목록은 `md:hidden`으로 동일한 필터/페이지네이션 행을 동일 배지·링크·액션과 함께 렌더링한다. 적용: **감사 로그**(`settings/Audit.tsx`), **알림 히스토리**(`settings/AlertSettings.tsx`), **방화벽 포트맵**(`components/portmap/PortMapTable.tsx`). 새 i18n 문자열 없이 기존 컬럼 헤더 키 재사용.

---

## shadcn/ui 컴포넌트

| 컴포넌트 | 파일 | 용도 |
|----------|------|------|
| Button | `web/src/components/ui/button.tsx` | 범용 버튼 (variant: default/outline/ghost/destructive, size: default/sm/icon-xs/icon-sm/xs/lg) |
| Card | `web/src/components/ui/card.tsx` | 카드 컨테이너 (현재 직접 사용하지 않고 Tailwind 클래스로 카드 스타일 구현) |
| Checkbox | `web/src/components/ui/checkbox.tsx` | 체크박스 |
| ChoiceStrip | `web/src/components/ui/choice-strip.tsx` | 몇 안 되는 값 중 하나(라디오). 탭 줄과 같은 모양이지만 화면이 아니라 값을 바꾼다 |
| SwitchRow | `web/src/components/ui/switch-row.tsx` | 켜고 끄는 한 줄: 줄 전체가 스위치(`role="switch"`)이고 글이 이름이다 |
| Input | `web/src/components/ui/input.tsx` | 텍스트 입력 필드 |
| Label | `web/src/components/ui/label.tsx` | 폼 라벨 |
| Table | `web/src/components/ui/table.tsx` | 데이터 테이블 (Table, TableHeader, TableBody, TableRow, TableHead, TableCell) |
| Badge | `web/src/components/ui/badge.tsx` | 배지 (현재 인라인 스타일로 배지 구현하여 직접 사용은 제한적) |
| Dialog | `web/src/components/ui/dialog.tsx` | 모달 다이얼로그 (Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter) |
| DropdownMenu | `web/src/components/ui/dropdown-menu.tsx` | 드롭다운 메뉴 |
| ContextMenu | `web/src/components/ui/context-menu.tsx` | 우클릭 컨텍스트 메뉴 |
| Select | `web/src/components/ui/select.tsx` | 드롭다운 셀렉트 |
| Slider | `web/src/components/ui/slider.tsx` | 슬라이더 |
| Tabs | `web/src/components/ui/tabs.tsx` | 탭 인터페이스 (Tabs, TabsList, TabsTrigger, TabsContent) |
| Sonner (Toaster) | `web/src/components/ui/sonner.tsx` | 토스트 알림 래퍼 (sonner 라이브러리 커스텀 래퍼, lucide 아이콘 사용) |

---

## 커스텀 훅

| 훅 | 파일 | 용도 |
|----|------|------|
| useWebSocket | `web/src/hooks/useWebSocket.ts` | WebSocket 연결 관리 훅. `api.buildWsUrl` 비동기 호출로 **단발성 ws-ticket을 먼저 발급**(JWT가 URL에 남지 않음, 실패 시 `?token=` 폴백), 자동 재연결(기본 3초), JSON 메시지 자동 파싱. 반환값: `{ connected, send, ws }`. Dashboard와 Processes 페이지에서 사용. |
| useVisibleInterval | `web/src/hooks/useVisibleInterval.ts` | (v0.49.0) 탭 가시성 기반 폴링 — 문서가 숨겨지면 인터벌 일시정지. 셸의 클러스터 상태·노드 목록(`Layout`·`useServerScope`)/ClusterNodes/Processes/Services 등에 적용. |
| useServerScope | `web/src/hooks/useServerScope.ts` | 셸의 서버 범위 — 페이지가 작동하는 서버와 클러스터의 서버 목록. `Layout`이 `useServerScopeState`로 소유해 `ServerScopeContext`로 내려 주고, 사이드바·더보기·범위 줄·서버 고르기·터미널 서버 칩·탭 줄이 `useServerScope()`로 읽는다. 값: `clusterEnabled`·`status`·`nodes`(마지막으로 받은 목록, 실패해도 남는다)·`nodesError`·`localId`·`selected`(`api.currentNode`, 접속 중인 서버는 `null`)·`currentId`·`current`·`currentName`(목록 이름 → 호스트명 → id)·`missing`(목록에 없어 접속 중인 서버로 바꾼 서버)·`switchTo(id)`(보던 화면에 머물고 주소를 replace, `모든 서버` 화면에서만 `/dashboard?node=`로 가며 `true`)·`reloadNodes()`·`href(to)`(메뉴·탭 링크, `menuHref`). 노드 목록은 15초 폴링 + `sfpanel:cluster-changed`. 주소와 저장소를 맞추는 규칙은 localStorage 표의 `sfpanel_current_node`. 서버가 바뀔 때마다 `sfpanel:node-changed`를 보낸다(아래 "Android 앱 브리지" 절) |
| useIsMobile | `web/src/hooks/useIsMobile.ts` | 뷰포트 브레이크포인트 감지 — 모바일 셸(BottomNav)·카드 폴백 분기용. |
| useApiAction | `web/src/hooks/useApiAction.ts` | 공통 API 호출 래퍼 — 로딩 상태 + 에러 토스트 처리를 표준화. |

### useWebSocket 옵션

```typescript
interface UseWebSocketOptions {
  url: string                    // WebSocket 경로 (예: '/ws/metrics')
  onMessage?: (data: any) => void // 메시지 수신 콜백
  autoReconnect?: boolean        // 자동 재연결 (기본 true)
  reconnectInterval?: number     // 재연결 간격 ms (기본 3000)
}
```

---

## API 클라이언트 메서드

**파일**: `web/src/lib/api.ts`

싱글턴 클래스 `ApiClient` (export: `api`). `request(path, { node })`의 `node`는 그 한 번의 요청이 갈 노드로, 고른 노드(`currentNode`) 대신 `?node=`에 들어간다 — 여러 노드를 한꺼번에 읽는 화면(실행 현황)이 패널 전체가 따르는 선택을 옮기지 않으려고. `local: true`와 `/cluster/*` 규칙은 그대로(둘 다 `?node=`를 붙이지 않는다). 매니저는 자기 ID를 받으면 스스로 답하므로 로컬 노드도 ID로 부를 수 있다. JWT 액세스 토큰은 **sessionStorage**에 저장한다(탭을 닫으면 사라지므로 XSS 노출 창이 열려 있는 탭으로 좁혀진다 — 세션을 이어주는 것은 httpOnly 리프레시 쿠키다). 모든 요청에 `Authorization: Bearer <token>` 헤더 자동 포함. 응답은 `{ success, data, error }` 형식으로 래핑되며, `success === false` 시 Error throw.

### 토큰 관리
| 메서드 | 설명 |
|--------|------|
| `setTokenPair(token, refreshToken?)` | 액세스+리프레시 토큰 설정 + sessionStorage 저장 |
| `clearToken()` | 토큰 제거 + sessionStorage 삭제 (구버전 localStorage 잔여분도 함께) |
| `getToken(): string \| null` | 현재 토큰 반환 |
| `isAuthenticated(): boolean` | 토큰 존재 여부 |
| `bootstrapSession(): Promise<boolean>` | 페이지 로드당 한 번, 리프레시 쿠키로 세션 복구를 시도한다. 토큰이 이미 있으면 왕복 없이 `true`. 동시 호출은 한 번의 시도를 공유하고, 실패한 시도는 다시 하지 않는다. 탭 사이에서도 이 시도를 직렬화한다 — 리프레시 쿠키는 쓸 때마다 회전하고 서버는 이미 쓴 토큰이 다시 오면 도난으로 보고 패밀리 전체를 폐기하므로, 함께 열린 두 탭이 같은 쿠키를 동시에 내밀면 안 된다. Web Locks가 있으면 그것을(보안 컨텍스트 전용이라 http 패널에는 없다), 없으면 localStorage 리스(`sfpanel_bootstrap_lock`)를 쓰고 5초 뒤에는 기다리지 않고 진행한다 |

### 인증 (Auth)
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `login(username, password, totpCode?)` | POST | `/auth/login` | `{ token: string }` | 로그인 |
| `getSetupStatus()` | GET | `/auth/setup-status` | `{ setup_required: boolean }` | 셋업 필요 여부 |
| `setupAdmin(username, password)` | POST | `/auth/setup` | `{ token: string }` | 초기 관리자 생성 |
| `changePassword(currentPassword, newPassword)` | POST | `/auth/change-password` | - | 비밀번호 변경 |
| `setup2FA()` | POST | `/auth/2fa/setup` | `{ secret: string; url: string }` | 2FA 설정 시작 |
| `verify2FA(secret, code)` | POST | `/auth/2fa/verify` | - | 2FA 코드 검증 |
| `disable2FA(password, totpCode?)` | DELETE | `/auth/2fa` | `{ message }` | (v0.38.0) 2FA 비활성화. **비밀번호 + 현재 TOTP 코드** 필요 |
| `get2FARecoveryStatus()` | GET | `/auth/2fa/recovery/status` | `{ generated, remaining }` | (v0.34.0) 복구 코드 생성 여부/잔여 개수 |
| `regenerate2FARecoveryCodes()` | POST | `/auth/2fa/recovery` | `{ codes: string[] }` | (v0.34.0) 복구 코드 생성/재생성 (평문은 이때만 반환) |

> **(v0.34.0)** `login()`은 4번째 인자 `recoveryCode?`를 받아 `{ username, password, totp_code, recovery_code }`를 전송한다.
>
> **리프레시 토큰 체인**: 로그인/셋업 응답의 액세스+리프레시 토큰 쌍을 저장하고(리프레시는 httpOnly 쿠키), 401 발생 시 내부 `tryRefresh()`가 `POST /auth/refresh`(공개 라우트, 회전식)로 **무중단 갱신** 후 원 요청을 1회 재시도한다. 동시 401은 단일 refresh 호출로 dedupe.
>
> 저장된 리프레시 토큰이 없어도 `tryRefresh()`는 요청을 보낸다. 서버가 본문보다 `sfpanel_refresh` 쿠키를 먼저 보고, 그 쿠키는 여기서 보이지 않기 때문이다 — 본문은 쿠키를 쓸 수 없는 클라이언트(데스크톱 래퍼)용 폴백이다. 같은 이유로 `credentials` 옵션을 두지 않는다(기본값 `same-origin`이 패널 자신의 출처에서 쿠키를 보내는 설정이다).
>
> **네트워크 실패**: `fetch` 자체가 거부하면(DNS·TLS·앞단 프록시가 끊음) 브라우저 문구 `Failed to fetch` 대신 번역된 `common.networkError`를 던진다. 원본은 `cause`에 남는다. i18n 부트스트랩이 `setApiTranslator()`로 번역기를 건네주며, 그전에는 영문 폴백이 쓰인다.
>
> **WS 티켓**: `buildWsUrl(path)`가 `POST /auth/ws-ticket`으로 60초 단발성 티켓을 로컬 노드에서 발급받아 `?ticket=`으로 URL을 구성한다(JWT가 URL에 남지 않음; 실패 시 레거시 `?token=` 폴백).
>
> **(v0.19.0) `streamHeaders(base?)`** — `request()`를 우회하는 raw fetch/XHR 스트리밍 호출(SSE, 바이너리 blob, multipart 업로드)용 헤더 빌더. **Bearer 토큰 + CSRF double-submit 토큰**(`X-CSRF-Token`, `sfpanel_csrf` 쿠키)을 함께 실어 `CSRFProtect`의 403을 방지한다. system 업데이트·backup/restore·image pull·compose deploy·각종 install·파일 업로드 등 모든 스트리밍 POST가 이 헬퍼를 경유.

### 설정 (Settings)
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getSettings()` | GET | `/settings` | `Record<string, string>` | 설정 조회 |
| `updateSettings(settings)` | PUT | `/settings` | - | 설정 업데이트 |

### 시스템 (System)
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getSystemInfo()` | GET | `/system/info` | `{ host: any; metrics: any; version?: string }` | 호스트 정보 + 메트릭 + 패널 버전 |
| `getTopProcesses()` | GET | `/system/processes` | `Array<ProcessInfo>` | 상위 프로세스 목록 |
| `getMetricsHistory()` | GET | `/system/metrics-history` | `Array<{ time, cpu, mem_percent }>` | 24시간 메트릭 히스토리 |
| `listProcesses(query?, sort?)` | GET | `/system/processes/list` | `{ processes: ProcessInfo[]; total: number }` | 프로세스 목록 (검색/정렬) |
| `killProcess(pid, signal?)` | POST | `/system/processes/{pid}/kill` | - | 프로세스 종료 |
| `reniceProcess(pid, nice)` | POST | `/system/processes/{pid}/renice` | `{ message, pid, nice }` | (v0.20.0) nice 값 변경 (−20..19) |
| `getBackupSchedule()` | GET | `/system/backup/schedule` | `{ schedule: BackupScheduleConfig; archives: BackupFile[] }` | (v0.26.0) 예약 백업 설정 + 아카이브 목록 |
| `updateBackupSchedule(cfg)` | PUT | `/system/backup/schedule` | `{ message }` | (v0.26.0) `{ enabled, interval_hours, retention }` 저장 |
| `runBackupNow()` | POST | `/system/backup/schedule/run` | `{ message, name }` | (v0.26.0) 백업 즉시 실행 |

> **(v0.20.0)** `ProcessInfo`에 `ppid`(부모 PID), `rss`(절대 RSS), `nice` 필드가 추가됨 (`web/src/types/api.ts`).

### Docker 컨테이너
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getContainers(node?)` | GET | `/docker/containers` | `Container[]` | 컨테이너 목록 (`node`를 주면 그 노드의 것) |
| `createContainer(config)` | POST | `/docker/containers` | `{ id, message }` | 컨테이너 생성 |
| `startContainer(id)` | POST | `/docker/containers/{id}/start` | - | 컨테이너 시작 |
| `stopContainer(id)` | POST | `/docker/containers/{id}/stop` | - | 컨테이너 중지 |
| `restartContainer(id)` | POST | `/docker/containers/{id}/restart` | - | 컨테이너 재시작 |
| `inspectContainer(id)` | GET | `/docker/containers/{id}/inspect` | ContainerInspectData | 컨테이너 상세정보 |
| `containerStats(id)` | GET | `/docker/containers/{id}/stats` | `{ cpu_percent, mem_usage, mem_limit, mem_percent }` | 컨테이너 리소스 통계 |
| `removeContainer(id)` | DELETE | `/docker/containers/{id}` | - | 컨테이너 삭제 |

### Docker 이미지
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getImages()` | GET | `/docker/images` | `any[]` | 이미지 목록 |
| `pullImage(image)` | POST | `/docker/images/pull` | - | 이미지 풀 |
| `removeImage(id)` | DELETE | `/docker/images/{id}` | - | 이미지 삭제 |
| `searchDockerHub(query, limit?)` | GET | `/docker/images/search` | `DockerHubSearchResult[]` | Docker Hub 이미지 검색 |
| `checkImageUpdates()` | GET | `/docker/images/updates` | (이미지별 최신 여부) | 실행 중 컨테이너 이미지의 레지스트리 업데이트 확인 |

### Docker 볼륨
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getVolumes()` | GET | `/docker/volumes` | `any[]` | 볼륨 목록 |
| `createVolume(name)` | POST | `/docker/volumes` | - | 볼륨 생성 |
| `removeVolume(name)` | DELETE | `/docker/volumes/{name}` | - | 볼륨 삭제 |

### Docker 네트워크
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getNetworks()` | GET | `/docker/networks` | `any[]` | 네트워크 목록 |
| `createNetwork(name, driver?)` | POST | `/docker/networks` | - | 네트워크 생성 |
| `removeNetwork(id)` | DELETE | `/docker/networks/{id}` | - | 네트워크 삭제 |

### Docker Prune
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `pruneContainers()` | POST | `/docker/prune/containers` | `PruneReport` | 미사용 컨테이너 정리 |
| `pruneImages()` | POST | `/docker/prune/images` | `PruneReport` | 미사용 이미지 정리 |
| `pruneVolumes()` | POST | `/docker/prune/volumes` | `PruneReport` | 미사용 볼륨 정리 |
| `pruneNetworks()` | POST | `/docker/prune/networks` | `PruneReport` | 미사용 네트워크 정리 |
| `pruneAll()` | POST | `/docker/prune/all` | `PruneAllReport` | 전체 리소스 정리 |

### Docker Compose
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getComposeProjects(node?)` | GET | `/docker/compose` | `ComposeProjectWithStatus[]` | 프로젝트 목록 (상태 포함, `node`를 주면 그 노드의 것) |
| `createComposeProject(name, yaml)` | POST | `/docker/compose` | - | 프로젝트 생성 |
| `getComposeProject(project)` | GET | `/docker/compose/{project}` | `{ project: ComposeProject; yaml: string }` | 프로젝트 상세 |
| `updateComposeProject(project, yaml)` | PUT | `/docker/compose/{project}` | - | 프로젝트 수정 |
| `deleteComposeProject(project)` | DELETE | `/docker/compose/{project}` | - | 프로젝트 삭제 |
| `composeUp(project)` | POST | `/docker/compose/{project}/up` | - | 프로젝트 시작 |
| `composeDown(project)` | POST | `/docker/compose/{project}/down` | - | 프로젝트 중지 |
| `getComposeServices(project)` | GET | `/docker/compose/{project}/services` | `ComposeService[]` | 서비스 목록 |
| `restartComposeService(project, service)` | POST | `/docker/compose/{project}/services/{service}/restart` | - | 서비스 재시작 |
| `stopComposeService(project, service)` | POST | `/docker/compose/{project}/services/{service}/stop` | - | 서비스 중지 |
| `startComposeService(project, service)` | POST | `/docker/compose/{project}/services/{service}/start` | - | 서비스 시작 |
| `getComposeServiceLogs(project, service, tail?)` | GET | `/docker/compose/{project}/services/{service}/logs` | `{ logs: string }` | 서비스 로그 |
| `getComposeEnv(project)` | GET | `/docker/compose/{project}/env` | `{ content: string }` | .env 파일 읽기 |
| `updateComposeEnv(project, content)` | PUT | `/docker/compose/{project}/env` | - | .env 파일 수정 |
| `checkStackUpdates(project)` | POST | `/docker/compose/{project}/check-updates` | (서비스별 diff) | 스택 이미지/정의 업데이트 확인 |
| `updateStack(project)` | POST | `/docker/compose/{project}/update` | - | 스택 풀+재생성 적용 |
| `updateStackStream(project, onEvent)` | POST(SSE) | `/docker/compose/{project}/update-stream` | (SSE) | 스택 업데이트 진행 스트리밍 |
| `importFromGit(req)` | POST | (compose git import) | - | GitHub repo에서 compose 파일 임포트 (Contents API 기반) |
| `applyHealthcheck(project, service, …)` | PUT | `/docker/compose/{project}/healthcheck/{service}` | - | 서비스 healthcheck 적용 |
| `removeHealthcheck(project, service, …)` | DELETE | `/docker/compose/{project}/healthcheck/{service}` | - | 서비스 healthcheck 제거 |
| `testHealthcheck(project, service, spec)` | POST | `/docker/compose/{project}/healthcheck/{service}/test` | (테스트 결과) | healthcheck 명령 시험 실행 |
| `migratePreflight` | POST | `/docker/compose/{project}/migrate/preflight` | - | 사전 점검 |
| `migrateStream` | POST(SSE) | `/docker/compose/{project}/migrate` | - | 노드 간 마이그레이션 |

### 파일 관리자
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `listFiles(path)` | GET | `/files?path=` | `any[]` | 파일/폴더 목록 |
| `readFile(path)` | GET | `/files/read?path=` | `{ content: string; size: number }` | 파일 읽기 |
| `writeFile(path, content)` | POST | `/files/write` | - | 파일 쓰기 |
| `createDir(path)` | POST | `/files/mkdir` | - | 디렉토리 생성 |
| `deletePath(path)` | DELETE | `/files?path=` | - | 파일/폴더 삭제 |
| `renamePath(oldPath, newPath)` | POST | `/files/rename` | - | 이름 변경 |
| `uploadFile(destPath, file, onProgress?, opts?: { overwrite?, signal? })` | POST | `/files/upload` | - | 파일 업로드 (XHR, FormData, 진행률 콜백; `overwrite`는 폼 필드 `overwrite=true`, `signal`의 abort가 XHR을 끊고 `AbortError`로 거부). 거절은 `request()`와 같은 `ApiError`(`status`·`code`·`details`, `apiErrorFrom`)로, 패널에 닿지 못하면 `common.networkError` 문구로 거부한다 |
| `downloadFile(path)` | GET | `/files/download?path=` | `Blob` | 파일 다운로드 |
| `searchFiles(path, q, limit?)` | GET | `/files/search` | (검색 결과 + 잘림 플래그) | (v0.21.0) 재귀 이름 검색 |
| `copyPath(src, dst)` | POST | `/files/copy` | - | (v0.21.0) 파일/디렉토리 복사 |
| `thumbnailUrl(path, size?)` | GET | `/files/thumbnail?path=&size=` | URL 문자열 | (v0.66.0) 격자 뷰 썸네일 URL. `<img>`는 헤더를 못 붙이므로 토큰이 쿼리에 실립니다 |

### 로그
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getLogSources()` | GET | `/logs/sources` | `LogSource[]` | 로그 소스 목록 (커스텀 포함) |
| `readLog(source, lines?)` | GET | `/logs/read?source=&lines=` | `{ source, lines[], total_lines }` | 로그 읽기 |
| `addCustomLogSource(name, path)` | POST | `/logs/custom-sources` | `{ id, source }` | 커스텀 로그 소스 추가 |
| `deleteCustomLogSource(id)` | DELETE | `/logs/custom-sources/{id}` | `{ message }` | 커스텀 로그 소스 삭제 |

### 크론 작업
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getCronJobs()` | GET | `/cron` | `any[]` | 크론 작업 목록 |
| `createCronJob(schedule, command)` | POST | `/cron` | - | 작업 생성 |
| `updateCronJob(id, schedule, command, enabled)` | PUT | `/cron/{id}` | - | 작업 수정 |
| `deleteCronJob(id)` | DELETE | `/cron/{id}` | - | 작업 삭제 |
| `runCronJob(id)` | POST | `/cron/{id}/run` | `{ output, success, error? }` | (v0.21.0 영역) 작업 즉시 실행 |

### 네트워크 관리
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getNetworkInterfaces(node?)` | GET | `/network/interfaces` | `NetworkInterfaceInfo[]` | 네트워크 인터페이스 목록 |
| `getNetworkInterface(name)` | GET | `/network/interfaces/{name}` | `any` | 인터페이스 상세 |
| `configureInterface(name, config)` | PUT | `/network/interfaces/{name}` | - | 인터페이스 설정 |
| `applyNetworkConfig()` | POST | `/network/apply` | `{ message }` | 네트워크 설정 적용 |
| `getDNSConfig()` | GET | `/network/dns` | `{ servers[], search[] }` | DNS 설정 조회 |
| `configureDNS(config)` | PUT | `/network/dns` | - | DNS 설정 변경 |
| `getRoutes()` | GET | `/network/routes` | `any[]` | 라우팅 테이블 |
| `getBonds()` | GET | `/network/bonds` | `any[]` | 본드 인터페이스 목록 |
| `createBond(data)` | POST | `/network/bonds` | - | 본드 생성 |
| `deleteBond(name)` | DELETE | `/network/bonds/{name}` | - | 본드 삭제 |

> 위 표는 v0.9.0 기준이며 WireGuard/Tailscale 메서드는 본문 페이지 섹션(Network > NetworkWireGuard / NetworkTailscale)에 정리되어 있다. v0.28.0 WireGuard 피어 관리 신규 메서드: `generateWireGuardKeypair()`(POST `/network/wireguard/keypair`), `addWireGuardPeer(name, peer)`(POST `.../configs/:name/peers`), `removeWireGuardPeer(name, publicKey)`(DELETE `.../configs/:name/peers?public_key=`), `setWireGuardAutostart(name, enabled)`(POST `.../configs/:name/autostart`).

### WireGuard 알림 (Alert) — webhook 채널
> **(v0.25.0)** 알림 채널 타입에 **webhook**이 Discord/Telegram에 추가되었다. AlertSettings 폼에서 채널 타입 `webhook` 선택 시 `webhook_url`을 입력하며, 서버가 Slack/Mattermost 호환 `text` + 구조화 필드를 POST한다. (전용 api.ts 메서드 없이 `/alerts/channels` POST의 `config.webhook_url`로 전송 — AlertSettings 섹션 참조.)

### 클러스터 (Cluster) — 캠페인 신규 메서드
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `listClusterTokens()` | GET | `/cluster/tokens` | `{ tokens: ClusterTokenInfo[] }` | (v0.19.0) 발급 토큰 목록(마스킹) |
| `revokeClusterToken(id)` | DELETE | `/cluster/tokens/{id}` | `{ revoked }` | (v0.19.0) 토큰 취소 |
| `updateClusterNodeAddress(nodeId, apiAddr, grpcAddr)` | PATCH | `/cluster/nodes/{nodeId}/address` | `{ node_id, api_address, grpc_address }` | (v0.19.0) 노드 광고 주소 편집 |
| `leaveCluster(force?)` | POST | `/cluster/leave` | `{ message }` | (v0.19.0) 로컬 노드 클러스터 탈퇴 (`?force=true`) |
| `clusterUpdateStream(onEvent, agentsAtATime, leaderId?)` | POST | `/cluster/update` | (SSE) | 클러스터 업데이트 SSE 스트림. 본문은 늘 `{ mode: 'rolling', wave_size }`; `leaderId`는 이 매니저가 리더가 아닐 때 |
| `convertClusterNode(id)` | POST | `/cluster/nodes/{id}/convert` | `ClusterConvertResponse` (`{ message, node_id, warnings? }`) | 매니저 → 같은 ID의 에이전트 전환 시작(202). 끝은 노드 목록으로 판정 |
| `promoteClusterNode(id)` | POST | `/cluster/nodes/{id}/promote` | `ClusterPromoteResponse` (`{ message, node_id }`) | 에이전트 → 같은 ID의 매니저 승격 시작(202) |
| `getClusterRotation()` | GET | `/cluster/rotation` | `ClusterRotationStatus` | 네 교체의 노드별 상태(리더가 답함, 비밀 없음) |
| `rotateClusterJWT()` | POST | `/cluster/rotate/jwt` | `{ generation, message }` | 새 JWT 키(200). 이 세션도 끝난다 |
| `rotateClusterProxy()` | POST | `/cluster/rotate/proxy` | `{ generation, message }` | 내부 프록시 비밀 교체 시작(202) |
| `rotateClusterAgentKeys()` | POST | `/cluster/rotate/agent-keys` | `{ generation, message }` | 에이전트 키 교체 시작(202) |
| `rotateClusterCA(phaseTimeout?)` | POST | `/cluster/rotate/ca` | `{ rotation: CARotation, message }` | CA 교체 시작(202), 본문 `{ phase_timeout }` |
| `abortClusterCARotation()` | POST | `/cluster/rotate/ca/abort` | `{ rotation: CARotation, message }` | promote 전의 CA 교체를 멈추고 현재 CA 유지(202) |

### 디스크 관리
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `checkSmartmontools()` | GET | `/disks/smartmontools-status` | `{ installed }` | smartmontools 설치 확인 |
| `installSmartmontools()` | POST | `/disks/install-smartmontools` | `{ message, output }` | smartmontools 설치 |
| `getDiskOverview()` | GET | `/disks/overview` | `any` | 디스크 개요 |
| `getDiskSmart(device)` | GET | `/disks/{device}/smart` | `SmartInfo` | SMART 정보 (셀프 테스트 로그 `self_tests` 포함) |
| `runSmartTest(device, type)` | POST | `/disks/{device}/smart/test` | `{ message, output }` | (v0.27.0) SMART 셀프 테스트 실행 (`'short' \| 'long'`) |
| `getDiskIOStats()` | GET | `/disks/iostat` | `IOStat[]` | I/O 통계 |
| `getDiskUsage(path, depth?)` | POST | `/disks/usage` | `DiskUsageEntry` | 디스크 사용량 |
| `getPartitions(device)` | GET | `/disks/{device}/partitions` | `any` | 파티션 목록 |
| `createPartition(device, data)` | POST | `/disks/{device}/partitions` | - | 파티션 생성 |
| `deletePartition(device, partition)` | DELETE | `/disks/{device}/partitions/{partition}` | - | 파티션 삭제 |
| `getFilesystems()` | GET | `/filesystems` | `Filesystem[]` | 파일시스템 목록 |
| `formatPartition(data)` | POST | `/filesystems/format` | - | 파티션 포맷 |
| `mountFilesystem(data)` | POST | `/filesystems/mount` | - | 마운트 |
| `unmountFilesystem(mountPoint)` | POST | `/filesystems/unmount` | - | 언마운트 |
| `resizeFilesystem(data)` | POST | `/filesystems/resize` | - | 파일시스템 리사이즈 |
| `getLVMPVs()` | GET | `/lvm/pvs` | `PhysicalVolume[]` | PV 목록 |
| `getLVMVGs()` | GET | `/lvm/vgs` | `VolumeGroup[]` | VG 목록 |
| `getLVMLVs()` | GET | `/lvm/lvs` | `LogicalVolume[]` | LV 목록 |
| `createPV(device)` | POST | `/lvm/pvs` | - | PV 생성 |
| `createVG(name, pvs)` | POST | `/lvm/vgs` | - | VG 생성 |
| `createLV(name, vg, size)` | POST | `/lvm/lvs` | - | LV 생성 |
| `removePV(name)` | DELETE | `/lvm/pvs/{name}` | - | PV 삭제 |
| `removeVG(name)` | DELETE | `/lvm/vgs/{name}` | - | VG 삭제 |
| `removeLV(vg, name)` | DELETE | `/lvm/lvs/{vg}/{name}` | - | LV 삭제 |
| `resizeLV(data)` | POST | `/lvm/lvs/resize` | - | LV 리사이즈 |
| `getRAIDArrays()` | GET | `/raid` | `RAIDArray[]` | RAID 배열 목록 |
| `getRAIDDetail(name)` | GET | `/raid/{name}` | `RAIDArray` | RAID 상세 |
| `createRAID(data)` | POST | `/raid` | - | RAID 생성 |
| `deleteRAID(name)` | DELETE | `/raid/{name}` | - | RAID 삭제 |
| `addRAIDDisk(name, device)` | POST | `/raid/{name}/add` | - | RAID 디스크 추가 |
| `removeRAIDDisk(name, device)` | POST | `/raid/{name}/remove` | - | RAID 디스크 제거 |
| `getSwapInfo()` | GET | `/swap` | `SwapInfo` | 스왑 정보 |
| `createSwap(data)` | POST | `/swap` | - | 스왑 생성 |
| `removeSwap(path)` | DELETE | `/swap` | - | 스왑 삭제 |
| `setSwappiness(value)` | PUT | `/swap/swappiness` | - | 스왑피니스 설정 |
| `checkSwapResize(path)` | GET | `/swap/resize-check` | `SwapResizeInfo` | 스왑 리사이즈 가능 여부 |
| `resizeSwap(data)` | PUT | `/swap/resize` | `{ steps[], message? }` | 스왑 리사이즈 |

### 패키지 관리
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `checkUpdates()` | GET | `/packages/updates` | `{ updates[], total, last_checked }` | 업데이트 확인 |
| `upgradePackages(packages?)` | POST | `/packages/upgrade` | - | 패키지 업그레이드 |
| `installPackage(name)` | POST | `/packages/install` | - | 패키지 설치 |
| `removePackage(name)` | POST | `/packages/remove` | - | 패키지 제거 |
| `searchPackages(query)` | GET | `/packages/search?q=` | `{ packages[], total, query }` | 패키지 검색 |
| `getDockerStatus()` | GET | `/packages/docker-status` | `{ installed, version, running, compose_available }` | Docker 상태 |
| `installDocker()` | POST | `/packages/install-docker` | - | Docker 설치 (SSE 스트리밍) |

### 방화벽 (UFW)
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getFirewallStatus()` | GET | `/firewall/status` | `{ active, default_incoming, default_outgoing }` | UFW 상태 조회 |
| `enableFirewall()` | POST | `/firewall/enable` | `{ message }` | UFW 활성화 |
| `disableFirewall()` | POST | `/firewall/disable` | `{ message }` | UFW 비활성화 |
| `getFirewallRules()` | GET | `/firewall/rules` | `{ rules: UFWRule[], total }` | UFW 규칙 목록 |
| `addFirewallRule(data)` | POST | `/firewall/rules` | `{ message, output }` | UFW 규칙 추가 |
| `deleteFirewallRule(number)` | DELETE | `/firewall/rules/{number}` | `{ message }` | UFW 규칙 삭제 |
| `getPortMap(node?)` | GET | `/system/portmap` | (호스트 포트별 통합 뷰) | 포트 맵 — UFW 규칙 + Docker DNAT + 호스트 프로세스 통합 조회 |
| `getGuests(node?)` | GET | `/system/guests` | `PveGuest[]` | Proxmox VE 노드의 가상 머신·LXC (Proxmox가 아니면 `[]`, 목록을 못 받으면 500 `PVE_GUESTS_ERROR`, 이전 버전 노드는 404) |

### Fail2ban
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getFail2banStatus()` | GET | `/fail2ban/status` | `{ installed, running, version }` | Fail2ban 상태 확인 |
| `installFail2ban()` | POST | `/fail2ban/install` | `{ message }` | Fail2ban 설치 |
| `getFail2banTemplates()` | GET | `/fail2ban/templates` | `{ templates[] }` | jail 템플릿 목록 |
| `createFail2banJail(data)` | POST | `/fail2ban/jails` | `{ message }` | jail 생성 |
| `deleteFail2banJail(name)` | DELETE | `/fail2ban/jails/{name}` | `{ message }` | jail 삭제 |
| `getFail2banJails()` | GET | `/fail2ban/jails` | `{ jails: Fail2banJail[], total }` | jail 목록 |
| `getFail2banJailDetail(name)` | GET | `/fail2ban/jails/{name}` | `Fail2banJail` | jail 상세 정보 |
| `updateFail2banJailConfig(name, config)` | PUT | `/fail2ban/jails/{name}/config` | `{ message }` | jail 설정 변경 |
| `enableFail2banJail(name)` | POST | `/fail2ban/jails/{name}/enable` | `{ message }` | jail 활성화 |
| `disableFail2banJail(name)` | POST | `/fail2ban/jails/{name}/disable` | `{ message }` | jail 비활성화 |
| `unbanFail2banIP(jail, ip)` | POST | `/fail2ban/jails/{jail}/unban` | `{ message }` | IP 차단 해제 |

### 앱스토어 (App Store)
| 메서드 | HTTP | 경로 | 반환 타입 | 설명 |
|--------|------|------|-----------|------|
| `getAppStoreCategories()` | GET | `/appstore/categories` | `AppStoreCategory[]` | 카테고리 목록 |
| `getAppStoreApps(category?)` | GET | `/appstore/apps` | `AppStoreApp[]` | 앱 목록 (카테고리 필터) |
| `getAppStoreApp(id)` | GET | `/appstore/apps/{id}` | `{ app, compose, readme, readme_base_url, port_status[] }` | 앱 상세 + Compose + README + 포트 상태 |
| (직접 `fetch`) | POST | `/appstore/apps/{id}/install` | **SSE** `{stage,message,done,success}` | 앱 설치 (스트리밍; 래퍼 메서드 없음) |
| `getInstalledApps()` | GET | `/appstore/installed` | `InstalledApp[]` | 설치된 앱 목록 |
| `uninstallApp(id, keepData?)` | DELETE | `/appstore/apps/{id}` | `{ message }` | (v0.42.0) 앱 언인스톨 — compose down + 스택 디렉토리 제거(옵션으로 데이터 보존) |
| `refreshAppStore()` | POST | `/appstore/refresh` | `{ message: string; apps: number; categories: number }` | 캐시 갱신 |

---

## 타입 정의

**파일**: `web/src/types/api.ts`

### ApiResponse<T>
```typescript
interface ApiResponse<T> {
  success: boolean
  data?: T
  error?: { code: string; message: string }
}
```

### 인증
```typescript
interface LoginRequest { username: string; password: string; totp_code?: string }
interface LoginResponse { token: string }
```

### 시스템
```typescript
interface HostInfo {
  hostname: string; os: string; platform: string;
  kernel: string; uptime: number; num_cpu: number
}
interface Metrics {
  cpu: number; mem_total: number; mem_used: number; mem_percent: number;
  swap_total: number; swap_used: number; swap_percent: number;
  disk_total: number; disk_used: number; disk_percent: number;
  net_bytes_sent: number; net_bytes_recv: number; timestamp: number
}
interface SystemInfo { host: HostInfo; metrics: Metrics }
```

### Docker
```typescript
interface Container {
  Id: string; Names: string[]; Image: string; State: string;
  Status: string; Ports: ContainerPort[]; Created: number;
  Labels: Record<string, string>
}
interface ContainerPort { PrivatePort: number; PublicPort: number; Type: string }
interface DockerImage {
  Id: string; RepoTags: string[]; Size: number; Created: number;
  in_use: boolean; used_by: string[]
}
interface DockerVolume {
  Name: string; Driver: string; Mountpoint: string; CreatedAt: string;
  in_use: boolean; used_by: string[]
}
interface DockerNetwork {
  Id: string; Name: string; Driver: string; Scope: string;
  in_use: boolean; used_by: string[]
}
interface ComposeProject {
  name: string; compose_file: string; has_env: boolean; path: string
}
interface ComposeProjectWithStatus extends ComposeProject {
  service_count: number; running_count: number; real_status: string
}
interface ComposeService {
  name: string; container_id: string; image: string;
  state: string; status: string; ports: string
}
interface ContainerCreateConfig {
  name: string; image: string; cmd?: string[]; env?: string[];
  ports?: Record<string, string>; volumes?: Record<string, string>;
  restart_policy?: string; memory_limit?: number; cpu_quota?: number;
  network_mode?: string; hostname?: string; labels?: Record<string, string>;
  auto_start?: boolean
}
interface DockerHubSearchResult {
  name: string; description: string; star_count: number; is_official: boolean
}
interface PruneReport { deleted: number; space_reclaimed?: number }
interface PruneAllReport {
  containers: PruneReport; images: PruneReport;
  volumes: PruneReport; networks: PruneReport
}
type MigrateDisposition = 'retain' | 'delete' | 'clone'
interface MigratePreflightFinding { code: string; message: string }
interface MigratePreflightReport {
  blocks: MigratePreflightFinding[]; warnings: MigratePreflightFinding[]
}
interface MigratePhaseEvent {
  phase: string; message: string; done: boolean
}
```

### 네트워크
```typescript
interface NetworkInterfaceInfo {
  name: string; type: string; state: string; mac_address: string;
  mtu: number; speed: number; addresses: NetworkAddress[];
  is_default: boolean; driver: string;
  tx_bytes: number; rx_bytes: number; tx_packets: number; rx_packets: number;
  tx_errors: number; rx_errors: number; bond_info?: BondInfo
}
interface NetworkAddress { address: string; prefix: number; family: string }
interface BondInfo { mode: string; slaves: string[]; primary: string }
interface InterfaceConfig {
  dhcp4: boolean; dhcp6: boolean; addresses: string[];
  gateway4: string; gateway6: string; dns: string[]
}
interface InterfaceDetail extends NetworkInterfaceInfo { config: InterfaceConfig | null }
interface DNSConfig { servers: string[]; search: string[] }
interface NetworkRoute {
  destination: string; gateway: string; interface: string;
  metric: number; protocol: string; scope: string
}
```

### 디스크 관리
```typescript
interface BlockDevice {
  name: string; size: number; type: string; fstype: string;
  mountpoint: string; model: string; serial: string;
  rotational: boolean; readonly: boolean; transport: string;
  state: string; vendor: string; children?: BlockDevice[]
}
interface SmartInfo {
  device_path: string; model_name: string; serial_number: string;
  firmware_version: string; healthy: boolean; temperature: number;
  power_on_hours: number; attributes: SmartAttr[]
}
interface SmartAttr {
  id: number; name: string; value: number; worst: number;
  threshold: number; raw_value: string
}
interface Filesystem {
  source: string; fstype: string; size: number; used: number;
  available: number; use_percent: number; mount_point: string
}
interface PhysicalVolume { name: string; vg_name: string; size: string; free: string; attr: string }
interface VolumeGroup { name: string; size: string; free: string; pv_count: number; lv_count: number; attr: string }
interface LogicalVolume {
  name: string; vg_name: string; size: string; attr: string;
  path: string; pool_lv: string; data_percent: string
}
interface RAIDArray {
  name: string; level: string; state: string; size: number;
  devices: RAIDDisk[]; active: number; total: number; failed: number; spare: number
}
interface RAIDDisk { device: string; state: string; index: number }
interface SwapEntry { name: string; type: string; size: number; used: number; priority: number }
interface SwapInfo { total: number; used: number; free: number; swappiness: number; entries: SwapEntry[] }
interface IOStat {
  device: string; read_ops: number; write_ops: number;
  read_bytes: number; write_bytes: number; io_time: number
}
interface DiskUsageEntry { path: string; size: number; children?: DiskUsageEntry[] }
```

### 크론 작업
```typescript
interface CronJob {
  id: number; schedule: string; command: string;
  enabled: boolean; raw: string; type: 'job' | 'env' | 'comment'
}
```

### 방화벽 (UFW)
```typescript
interface UFWStatus {
  active: boolean; default_incoming: string; default_outgoing: string
}
interface UFWRule {
  number: number; to: string; action: string;
  from: string; comment: string; v6: boolean
}
interface AddRuleRequest {
  action: string; port: string; protocol: string;
  from: string; to: string; comment: string
}
```

### Fail2ban
```typescript
interface Fail2banStatus {
  installed: boolean; running: boolean; version: string
}
interface Fail2banJail {
  name: string; enabled: boolean; filter: string;
  banned_count: number; total_banned: number; banned_ips: string[];
  max_retry: number; ban_time: string; find_time: string
}
```

### 앱스토어 (App Store)
```typescript
interface AppStoreCategory {
  id: string; name: { ko: string; en: string }; icon: string
}
interface AppStoreEnvVar {
  key: string; label: { ko: string; en: string }; type: string;
  default: string; required: boolean; generate: string
}
interface AppStoreApp {
  id: string; name: string;
  description: { ko: string; en: string };
  category: string; version: string;
  website: string; source: string;
  ports: string[]; env: AppStoreEnvVar[];
  installed: boolean
}
interface InstalledApp {
  id: string;
  details: { version: string; installed_at: string }
}
```

---

## 유틸리티

### web/src/lib/utils.ts

| 함수 | 용도 |
|------|------|
| `cn(...inputs: ClassValue[]): string` | Tailwind CSS 클래스 병합 유틸리티 (clsx + tailwind-merge) |
| `formatBytes(bytes: number): string` | 바이트를 사람이 읽기 좋은 형식으로 변환 (B/KB/MB/GB/TB/PB). 여러 페이지에서 공유 사용. |

### web/src/lib/logParsers.ts

로그 파서 유틸리티. 원시 로그 라인을 구조화된 엔트리로 파싱하여 컬럼 뷰를 제공.

| 함수/타입 | 용도 |
|-----------|------|
| `hasParsedView(sourceId)` | 해당 로그 소스에 구조화된 파서가 있는지 확인 |
| `getParser(sourceId)` | 소스 ID에 해당하는 파서 반환 |
| `parseLogLines(sourceId, lines)` | 로그 라인 배열을 파싱된 엔트리 배열로 변환 |
| `LogParser<T>` | 파서 인터페이스 (parse 함수 + columns 정의) |
| `ColumnDef<T>` | 컬럼 정의 (key, i18nKey, width, render) |
| `ParsedLogEntry` / `RawLogEntry` / `LogEntry` | 로그 엔트리 타입 |
| `AuthLogEntry` | auth.log 파싱 결과 (service, pid, event, sourceIP, user, details) |
| `UFWLogEntry` | ufw.log 파싱 결과 (action, sourceIP, destPort, protocol, iface) |
| `SFPanelLogEntry` | sfpanel.log 파싱 결과 (method, uri, status, latency, remoteIP) |

지원하는 로그 소스:
- `auth`: auth.log (SSH 로그인, sudo, 세션 이벤트)
- `ufw`: ufw.log (방화벽 BLOCK/ALLOW/AUDIT/LIMIT)
- `sfpanel`: sfpanel.log (Echo HTTP 요청 JSON + Go 로그)

---

## i18n 키 구조

**설정 파일**: `web/src/i18n/index.ts`
- 라이브러리: i18next + react-i18next + i18next-browser-languagedetector
- 지원 언어: `en` (English), `ko` (한국어)
- 감지 순서: localStorage (`sfpanel_language`) -> 브라우저 언어
- fallback: `en`

**로케일 파일**: `web/src/i18n/locales/ko.json`, `web/src/i18n/locales/en.json`

| 네임스페이스 | 설명 | 주요 키 |
|-------------|------|---------|
| `common` | 공통 UI 텍스트 | moreActions, clearSearch, valueFrom, refresh, cancel, delete, create, save, loading, name, status, actions, created, edit, saving, creating |
| `layout` | 레이아웃/네비게이션 | brand, tagline, nav.dashboard/running/docker/appstore/files/cron/logs/processes/network/disk/firewall/packages/terminal/settings, logout, collapse, expand |
| `login` | 로그인 페이지 | title, subtitle, username, password, totpCode, signIn, signingIn, totpRequired |
| `setup` | 초기 셋업 | subtitle, username, password, confirmPassword, createAdmin, passwordMinLength, passwordMismatch |
| `dashboard` | 대시보드 | live, disconnected, hostInfo, hostname, os, platform, kernel, uptime, cpuCores, cpuUsage, memory, disk, network, chartTitle, topProcesses, dockerSummary, recentLogs, quickActions, sent, received |
| `processes` | 프로세스 관리 | total, searchPlaceholder, sortBy, sort_cpu/memory/pid/name, kill, killTitle, killConfirm, killDescription, cpuUsage, memUsage, swapUsage, running/sleeping/zombie/stopped/idle |
| `docker` | Docker 메인 | sidebar.stacks/containers/images/volumes/networks/prune |
| `docker.containers` | 컨테이너 관리 | count, total, running, stopped, name, image, status, ports, resources, terminal, stop, start, restart, logs, shell, inspect, memory, generalInfo, command, workingDir, hostname, portBindings, volumes, networkInfo, envVars, searchPlaceholder, stopTitle/restartTitle/deleteTitle + Confirm |
| `docker.containerCreate` | 컨테이너 생성 | title, subtitle, imagePlaceholder, containerName 등 |
| `docker.images` | 이미지 관리 | count, repoTag, imageId, size, pullImage, pullDescription, imageReference, pulling, pull, deleteTitle/Confirm |
| `docker.volumes` | 볼륨 관리 | count, driver, mountpoint, createVolume, createDescription, volumeName, deleteTitle/Confirm |
| `docker.networks` | 네트워크 관리 | count, id, driver, scope, createNetwork, createDescription, networkName, cannotDeletePredefined, deleteTitle/Confirm |
| `docker.compose` | Compose 관리 | count, newProject, createTitle, createDescription, projectName, composeFile, up, down, editTitle, editDescription, deleteTitle/Confirm |
| `docker.prune` | Docker 정리 | title, containers, images, volumes, networks, success 등 |
| `network` | 네트워크 관리 | interfaces, dnsServers, routes, bonding, configure, up, down, speed, bondMode 등 |
| `disk` | 디스크 관리 | tabs.overview/partitions/filesystems/lvm/raid/swap 등 |
| `settings` | 설정 페이지 | language, languageDescription, changePassword, currentPassword, newPassword, confirmNewPassword, twoFA, twoFAEnabled/NotConfigured, enable2FA, scanQR, secretKey, verificationCode, systemInfo, version, moved.title/tuning/terminal/upload, updateErrors.inProgress/downgrade, restoreErrors.managerBackupOnAgent/agentBackupOnManager |
| `cluster` | 클러스터 | nav, notEnabled, notRunning, stacks, init, join, overview, events, nodes, tokens, leave, tree, status, role, errors.routeNotOnAgent/agentAuthFailed/agentPanelInsecure/tokenKind/maxAgents/caRotating/quorum, warnings.leaveUnacknowledged/agentsNotReached/managerBackups |
| `terminal` | 터미널 | connectingLogs, connectingShell, connected, wsError, connectionClosed, notAuthenticated, newTab, noTabs, fontSmaller, fontLarger, search, searchPlaceholder, prev, next |
| `files` | 파일 관리자 | count, name, size, modified, permissions, empty, loading, newFile, newFolder, upload, edit, editFile, download, rename, renameTitle, deleteTitle, deleteConfirm |
| `cron` | 크론 작업 | showAll, newJob, tableTitle, schedule, command, type, presets, presetEveryMinute/Hour/Daily/Weekly/Monthly, createTitle, editTitle, deleteTitle |
| `logs` | 로그 뷰어 | sources, lines, live, autoScroll, refresh, clear, search, searchPlaceholder, totalLines, linesShown, connected, disconnected, download, col.timestamp/service/event/sourceIP/user/details/action/destPort/protocol/interface/method/status/latency |
| `packages` | 패키지 관리 | dockerStatus, dockerDescription, installDocker, systemUpdates, checkForUpdates, upgradeAll, searchAndInstall, search, install, remove, operationComplete, operationRunning |
| `firewall` | 방화벽 관리 | tabs.rules/ports/fail2ban, status, enable, disable, rules, addRule, deleteRule, ports, action, port, protocol, from, to, comment, listeningPorts |
| `firewall.fail2ban` | Fail2ban | status, install, jails, enable, disable, unban, bannedIPs, maxRetry, banTime, findTime |
| `running` | 실행 현황 | view.showCanvas/showBoard, search.*, totals.*, attention.*(줄 문장·링크), node.*, groups.stacks/standalone, stack.*, state.*, exited*, port.*, host.*, empty.*, notCluster.* (메뉴 이름은 `layout.nav.running`·`cluster.nav.running`) |
| `appStore` | 앱스토어 | title, searchPlaceholder, allCategories, install, installed, installing, installTitle, installDescription, envVars, refresh, refreshing, noApps, port, website, viewStack, generated |

**오류 코드 문구**: 서버 오류 봉투의 `code`는 `web/src/lib/codeMessages.ts`의 `CODE_MESSAGES`(코드 → i18n 키)로 번역되고, 서버의 영어 `message`는 대체값으로 남는다. `details`가 문구의 `{{…}}` 자리를 채운다. 목록에 없는 코드는 서버 메시지를 그대로 보인다 — 이유를 메시지에 싣는 거부(`CLUSTER_CONVERT_REFUSED`·`CLUSTER_PROMOTE_REFUSED`·`CLUSTER_ROTATION_REFUSED`)는 일부러 넣지 않는다. 탈퇴·해체·전환이 성공 응답의 `data.warnings`에 싣는 경고 코드의 문구도 이 표에 둔다. 번역은 `api.ts`의 `apiErrorFrom(status, body)` 한 곳에서 하며, `request()`와 `request()`를 거치지 않는 스트림(`errorFromResponse(res)`, 예: `clusterUpdateStream`)이 같은 `ApiError`(`status`·`code`·`details`, 그리고 번역 전 서버 문장 `serverMessage`)를 던진다. 봉투가 아닌 본문(프록시의 502 등)은 `HTTP <status>`다.

**클러스터의 기계를 부르는 말**: ko는 클러스터의 기계를 '서버'라고 부른다(`매니저`·`에이전트` 역할 이름은 그대로) — Proxmox 자기 화면의 말('Proxmox 노드', '노드 → …' 메뉴 경로)만 예외이고, `web/src/i18n/serverWord.test.ts`가 지킨다(셈은 '대', 접속 중인 서버의 표시는 `layout.server.attached`와 같은 말). en은 node를 유지한다.

**언어 검사 테스트**: `web/src/i18n/locales.test.ts`가 소스의 고정 키 `t('a.b')`와 `CODE_MESSAGES`의 모든 키를 `ko.json`·`en.json` 양쪽에서 찾고, 값 없이 부르는 키에 `{{…}}` 자리가 있으면 실패한다. 템플릿 키(`t(\`x.${y}\`)`)는 이 검사가 보지 못하므로, 값에 따라 키를 고를 때는 고정 키의 객체 맵을 쓴다.

---

## WebSocket 엔드포인트 정리

| 경로 | 용도 | 사용 페이지 |
|------|------|------------|
| `/ws/metrics` | 시스템 메트릭 실시간 스트리밍 (Metrics JSON) | Dashboard, Processes |
| `/ws/logs?source={source}` | 로그 실시간 스트리밍 | Logs |
| `/ws/terminal?session_id={id}` | 서버 셸 세션 (바이너리 + JSON resize) | Terminal |
| `/ws/docker/containers/{id}/exec` | 컨테이너 셸 접속 | DockerContainers (ContainerShell), DockerStacks (ContainerShell) |
| `/ws/docker/containers/{id}/logs` | 컨테이너 로그 스트리밍 | DockerContainers (ContainerLogs), DockerStacks (ContainerLogs) |
| `/ws/docker/compose/{project}/logs` | 스택(Compose 프로젝트) 로그 스트리밍 (`service` 필터) | DockerStacks (ComposeLogs) |
| `/ws/cluster/overview` | (v0.31.0) status + overview + recent events 통합 스냅샷 푸시(5s 샘플러, follower는 `stale`) | ClusterNodes (`useClusterList`) |

모든 WS는 **단발성 ws-ticket**(`POST /auth/ws-ticket`, `buildWsUrl`이 자동 발급) 우선 인증, 레거시 `?token=` 폴백. `/ws/terminal`·`/ws/docker/containers/{id}/exec` 오픈은 `audit_logs`에 기록된다(v0.53.0). `/ws/cluster/overview`만 노드 릴레이 대상이 아니다(클러스터 로컬 스냅샷).

---

## 디자인 패턴 요약

- **코드 분할**: 모든 페이지는 `React.lazy()` + `<Suspense>`로 동적 임포트. `PageLoader` 컴포넌트가 로딩 폴백.
- **면**: 회색 바탕(`--background` `#f2f4f6`) 위에 흰 카드(`--card`)를 놓고, 카드에는 테두리도 그림자도 없다 — 바탕과 카드의 밝기 차이가 경계다. 그림자(`shadow-float`)는 떠 있는 것(대화상자·메뉴·팝오버)에만 쓴다. 중립 채움(`--secondary`·`--muted`·`--accent`)은 불투명한 회색이 아니라 투명도 색이어서 흰 카드 위와 회색 바탕 위에서 모두 보인다(다른 내용 위에 겹치는 요소에는 쓰지 않는다)
- **카드 스타일**: `bg-card rounded-2xl p-5/p-6` (대부분 직접 Tailwind 클래스). 그림자·테두리 클래스를 붙이지 않는다
- **버튼**: `buttonVariants` — 채움(`default`)·옅은 채움(`weak`)·중립 채움(`secondary`, `outline`도 같은 모양)·글자만(`ghost`). 누르는 동안 0.96으로 줄어든다(동작 줄이기 설정에서는 줄지 않음). 전환은 바뀌는 속성만 지정한다. **켜진 스위치**(`aria-pressed`)는 `outline`·`ghost` 버튼이 스스로 옅은 파랑으로 바뀐다 — 화면이 `켜짐 ? 'default' : 'outline'`로 채움을 고르지 않는다. 채움은 화면의 주된 행동 하나의 모양이다(`e2e/tests/action-standards.spec.ts`)
- **페이지 머리**: `Section`이 그린다(위 "화면의 머리"). 화면은 제목·탭 줄·부제를 적지 않고, 할 수 있는 것만 `PageActions`로 넘긴다
- **발치 (`--foot`)**: 창 아래 가장자리에 붙박인 것의 높이(`index.css`) — 폰은 탭 막대(57px + 홈 표시줄 여백), 768px 이상은 0, 터미널에서는 입력 영역이 자기 높이(키보드가 올라오면 키보드까지)를 적는다. 떠 있는 것(토스트의 `offset`·`mobileOffset`, 구석의 조각들, 네트워크의 적용 바)과 메인의 아래 여백(`pb-foot`)은 모두 이것을 쓴다 — 막대의 높이를 숫자로 다시 적지 않는다
- **손가락 크기**: 폰(767px 이하)과 터치 기기에서는 화면·대화상자·시트의 버튼·입력 칸과 메뉴의 항목(드롭다운·오른쪽 누르기 메뉴·고르기 목록)이 44px 이상이다(`index.css`의 규칙 하나). 터미널은 자기 크기를 쓴다
- **탭**: 주소가 탭이면 `SubNavTabs`, 화면 안의 상태면 `ui/tabs`(`Tabs`·`TabsList`·`TabsTrigger`). 둘 다 `ui/tab-strip.ts`의 한 모양을 쓰므로 화면에서 띠의 색·모서리·글자 크기를 덮어쓰지 않는다. 열린 탭의 흰 손잡이는 `hooks/useActiveThumb`가 열린 탭의 상자에서 위치를 읽어 놓는다(탭의 상태 속성·글자·띠 크기가 바뀔 때 다시 읽는다 — Radix처럼 라이브러리가 상태를 가진 탭은 이 컴포넌트가 다시 그려지지 않는다)
- **움직임**: 이징은 하나(`ease-standard` = `cubic-bezier(0.2, 0, 0, 1)`), 전환은 바뀌는 속성만(`transition-all` 금지), 누름은 0.96(하단 탭의 아이콘만 0.84). 동작 줄이기 설정에서는 아무것도 움직이지 않는다 — 스타일시트가 전환·애니메이션을 0.01ms로 만들고, 스크립트로 시작하는 것(`enterView`)은 스스로 건너뛴다. 테마를 바꾸는 한 프레임 동안은 전환을 모두 멈춘다(`lib/theme.ts`, `.theme-switching`)
- **`cn()`과 글자 단계**: `lib/utils.ts`의 `cn()`은 `index.css`가 더한 글자 단계·그림자·이징 이름을 tailwind-merge에 알려 준다. 알려 주지 않으면 `text-micro` 뒤의 `text-primary`가 크기를 지운다 — 단계를 더하면 거기에도 적는다
- **토큰 밖 값 검사**: `web/src/designTokens.test.ts`가 임의 글자 크기(`text-[13px]`)·팔레트 색(`bg-red-500`)·hex·임의 모서리의 개수를 세어, 지금보다 늘면 실패한다. `transition-all`은 0이어야 한다
- **배지 스타일**: 인라인 `span` + `px-2 py-0.5 rounded-full text-[11px] font-medium` + 상태별 색상
- **색상 체계**: 글자·채움에 쓰는 주색은 `--primary`(`#0a5dd6`, 흰 글자와 회색 바탕 위 옅은 채움에서 모두 4.5:1 이상), 그래프·아이콘의 파랑은 `#3182f6`. Green(`#00c471`), Red(`#f04452`), Yellow(`#f59e0b`), Purple(`#8b5cf6`) — 라이트 기준 브랜드 값이며, **(v0.53.0)** 실제 렌더는 시맨틱 토큰 경유(하드코딩 hex를 토큰으로 정리, `.dark` 팔레트 활성화)
- **(v0.53.0) 다크모드**: `lib/theme.ts`가 `<html>`의 `.dark` 클래스를 단독 소유 — light/dark/system 선호(localStorage `sfpanel-theme`) + OS 변경 라이브 추종 + `index.html` pre-paint 인라인 스크립트
- **(v0.53.0) 키보드 접근성**: 전 인터랙티브 표면 focus-visible 링, 아이콘 전용 컨트롤 aria-label(기존 i18n 키 재사용), 클릭 전용 행/셀 keyboard-operable(role/tabIndex/Enter·Space), hover-전용 행 액션은 포커스 시에도 표시
- **글꼴**: Pretendard Variable을 번들에 넣어 패널이 직접 내준다(`@fontsource-variable/pretendard`의 `dynamic-subset.css`를 `main.tsx`가 가져온다). unicode-range로 나눈 92조각 중 화면의 글자가 쓰는 것만 받으며, 서비스 워커 선캐시에는 넣지 않는다(해시가 붙은 자산이라 HTTP 캐시가 보관). CSP의 `style-src`·`font-src`는 다른 호스트를 허용하지 않는다. `e2e/tests/typeface.spec.ts`가 글꼴과 스타일시트 요청이 패널 밖으로 나가지 않는 것을 확인한다
- **폰트 크기**: 글자 단계 유틸리티 `text-display`(26px, 페이지 제목)·`text-title`(22px)·`text-heading`(폰 17px, 768px 이상 16px — 카드 제목)·`text-body`(폰 15px, 768px 이상 14px — 본문)·`text-caption`(13px — 보조)·`text-micro`(12px, 하한). 화면은 이 단계만 쓴다(`text-[13px]` 같은 임의 크기와 `text-xs`를 쓰지 않는다). 터미널·로그 뷰어·차트·실행 현황 캔버스는 격자에 맞춘 자기 크기를 쓴다
- **말투(한국어)**: 문장은 해요체로 끝낸다 — `저장했어요`, `삭제할까요?`, `입력하세요`. 합니다체(`~습니다`, `~하시겠습니까?`)를 섞지 않는다. 버튼·제목·표 머리는 명사형 그대로
- **다이얼로그 패턴**: 확인 다이얼로그는 항상 취소/확인 버튼, 위험 작업은 `variant="destructive"`
- **폰의 대화상자는 아래 시트**: `ui/dialog.tsx`의 `DialogContent`는 640px 미만에서 화면 아래 가장자리에 붙는 시트다(위 모서리 24px, 아래에서 올라오고 아래로 나간다). 키보드가 올라오면 그 위에 선다 — `bottom-keyboard`·`max-h-sheet`(`index.css`)가 셸이 visual viewport에서 읽어 두는 `--app-h`를 따른다. 대화상자 안에서 스크롤하는 것(목록·로그·그림)의 높이는 `max-h-dialog-body`로 준다 — `vh`로 적으면 키보드를 모르고, 폰에서 버튼이 키보드 밑으로 들어간다. 바닥 버튼(`DialogFooter`)은 한 줄에 같은 폭·48px이고, 제 몫보다 긴 버튼은 다음 줄로 내려간다. 640px 이상에서는 가운데 창이고, 폭은 화면에서 양쪽 여백을 뺀 것과 화면이 준 `sm:max-w-*` 중 작은 쪽이다 — 화면이 좁은 창용 폭을 따로 적지 않는다. 끌어서 닫기는 없다(닫기 버튼·바깥 누르기·Esc)
- **(v0.30.0~v0.36.0) 확인/입력 다이얼로그 통일**: 네이티브 `window.confirm`/`window.prompt`는 앱 루트(`App.tsx`)의 `ConfirmProvider`/`PromptProvider` + `useConfirm()`/`usePrompt()` 훅으로 대체. 데이터 손실 가능 작업(디스크 포맷, 파티션/RAID 삭제, 클러스터 disband)은 `TypeToConfirmDialog`로 정확한 이름 입력 게이트.
- **(v0.33.0) 로딩/에러/빈 상태 3분기**: 목록 페이지는 Skeleton(첫 로드) / 인라인 빨강 에러 + Retry / empty state를 구분. 갱신이 실패하면 목록을 두고 그 위에 `StaleListNote`
- **(v0.35.0) 반응형 테이블**: 넓은 테이블은 `hidden md:*` 데스크톱 테이블 + `md:hidden` 모바일 목록. 새로 만드는 목록은 두 벌 대신 `RowList` 하나로 한다
- **에러 처리**: try/catch + toast.error, 에러 메시지는 err.message 또는 i18n 번역 키
- **기다리는 화면**: 화면이나 구역의 첫 응답을 기다리는 동안은 `components/LoadingBlock.tsx`를 그린다 — 올 것의 모양을 한 회색 블록(`rows`·`cards`·`form`·`lines`)이고, 알림 영역 하나가 "불러오는 중"을 말한다. 빈 화면 가운데의 돌아가는 원이나 "불러오는 중" 글자를 쓰지 않는다. 표가 자기 알림 영역을 이미 가진 곳(모니터링 에이전트의 서버 표)은 행의 글자를 그대로 둔다
- **일하는 버튼**: `<Button loading={flag}>`. 원이 라벨 자리에 겹쳐 돌고 라벨은 그 자리에 보이지 않게 남아, 버튼의 폭과 이름이 그대로다(`visibility`가 아니라 색·투명도로 숨긴다 — `visibility: hidden`은 화면 낭독기에서 이름을 지운다). 버튼 안에 `{flag && <Loader2 />}`를 직접 그리지 않는다 — 버튼이 넓어져 옆의 것이 밀린다
- **빈 목록**: `components/EmptyState.tsx` — 한 문장과, 그 화면에 만들기 동작이 있으면 그 버튼 하나
- **복사**: 복사한 뒤 체크로 바뀌었다 돌아오는 아이콘은 `components/CopyIcon.tsx`(두 글리프가 겹쳐 있다가 자리를 바꾼다)
- **목록의 움직임**: `hooks/useListMotion(order)` — 행들의 부모에 ref를, 각 행에 `data-row={키}`를 준다. 목록이 다시 그려질 때 자리가 바뀐 행은 있던 곳에서 미끄러져 오고, 새로 생긴 행은 나타난다(나간 행은 그냥 사라진다). `order`는 그려진 순서대로 이은 키라서, 순서가 그대로인 새로고침은 아무것도 재지 않는다. 첫 그리기·동작 줄이기·200행 초과에서는 움직이지 않는다. 적용: Docker 볼륨·네트워크·이미지, 서비스, 크론
- **오래 걸리는 명령(접어 두기)**: `components/OutputDialog.tsx`의 `useSSEOutput()`은 출력 상태를 페이지가 아니라 모듈에 둔다 — 명령을 시작한 페이지를 떠나도 출력이 쌓이고, 셸의 `components/OutputTray.tsx`가 어느 화면에서든 그것을 보여 준다. 진행 중인 창은 `접어 두기`(진행 중의 Esc도 같다)로 치우면 구석의 조각으로 남고, 조각을 누르면 다시 열린다. 시작한 페이지가 화면에 없으면 셸이 창을 직접 그린다. 한 번에 하나: 진행 중에 다른 명령의 `openOutput`은 진행 중인 창을 다시 띄우고, 그 명령의 `runStream`은 아무것도 보내지 않고 `common.output.busy`로 실패한다(두 로그가 한 창에 섞이지 않는다). 쓰는 곳: 패키지, Docker 설치 카드, 터미널의 도구 설치, Tailscale, 스택 배포·업데이트(`pages/docker/useStackProgress.ts` — 창은 `pages/Docker.tsx`가 그리고, `[pull]`·`[recreate]`·✅·❌로 시작하는 줄은 색을 입는다). 앱스토어 설치는 상세 창 안의 단계 표시를 그대로 쓰되, 진행 중에 창을 닫거나(`접어 두기`·Esc·X) 화면을 떠나면 그때까지의 줄이 공용 작업으로 넘어가 조각이 이어받는다(서버는 클라이언트가 끊겨도 설치를 끝낸다). 창 안에서 끝까지 본 설치는 조각을 남기지 않는다. 클러스터 업데이트·이미지 받기의 진행 화면은 별개다
- **값 막대**: 사용률 막대는 폭과 색을 `transition-[width,background-color] duration-500 ease-standard`로 바꾼다. 곁의 숫자는 `tabular-nums`
- **공유 유틸리티**: `formatBytes()`는 `web/src/lib/utils.ts`에서 공유 (각 페이지에서 중복 정의하지 않음)
- **사이드바**: 접기/펼치기 토글 지원, 상태 localStorage 영속화

---

## 상태 관리 현황

전역 상태 라이브러리는 **사용하지 않음** — Zustand / Context API / TanStack Query / SWR 어느 것도 도입되지 않았음. 모든 상태는 다음 중 하나:

- 페이지 내부 `useState` / `useEffect`
- `localStorage` (영속화)
- `ApiClient` 싱글턴 인스턴스의 private 필드 (토큰, 현재 노드 ID, Tauri 모드 플래그 등)
- 화면을 떠나도 남는 모듈 상태 — 명령 출력(`OutputDialog`), 클러스터 업데이트의 진행(`updateRun`), 저장하지 않은 초안과 페이지를 붙드는 것(`lib/pageHold.ts`)

### 저장하지 않은 글과 페이지 (`lib/pageHold.ts`)

새로고침이 잃거나 끊을 것을 가진 쪽이 `holdPage(종류)`로 페이지를 붙들고, 저장·전송·버리기·완료로 끝나면 돌려받은 함수로 놓는다. 무엇이든 붙들려 있으면 패널은 새 버전을 위해 스스로 새로고침하지 않는다(`lib/newVersion.ts`, 아래 "빌드"의 PWA).

| 종류 | 무엇 | 창을 닫을 때 브라우저가 묻는가 |
|---|---|---|
| `edit` | 고치다 만 문서 — 파일 편집기, 스택과 작업의 초안(`createDrafts` — 다른 화면에 다녀와도 남는다) | 묻는다(`beforeunload`는 이 모듈 한 곳에만 있다) |
| `message` | 터미널 작성창에 쓰고 보내지 않은 글 | 묻지 않는다 |
| `work` | 페이지가 기다림을 멈추면 서버가 끝내는 일 — `api.request()`의 쓰기, 스트림과 업로드(`holding(…)`으로 감싼 메서드), 컨테이너 셸 | 묻지 않는다 |

스택의 초안은 서버와 스택 이름으로 두고, 스택을 지우거나 옮기면 함께 버리고, 로그아웃하면(`api.onSignOut`) 모두 버린다. 액세스 토큰이 조용히 갱신되는 것은 로그아웃이 아니다. 서버가 세션을 끝내 로그인 화면으로 가야 할 때는 붙든 채로 이동하므로 브라우저가 먼저 묻는다.

### localStorage 영속화 키

액세스·리프레시 토큰(`token`, `refresh_token`)은 localStorage가 아니라 **sessionStorage**에 있다(`ApiClient`, 예전 localStorage 값은 처음 읽을 때 옮기고 지운다).

| 키 | 용도 | 관리 위치 |
|----|------|----------|
| `sfpanel_server_url` | Tauri 모드에서 원격 서버 URL | `Connect.tsx`, `ApiClient` |
| `sfpanel_current_node` | 클러스터에서 페이지가 다루는 서버의 ID, 접속 중인 서버면 없음(`null`) — 요청에 `?node=` 자동 주입(`/cluster/*` 제외). 주소의 `?node=`가 이기고(부팅 때, 그리고 주소가 바뀔 때마다), 서버 화면 주소에 `node`가 없으면 셸이 replace로 다시 붙인다(접속 중인 서버는 자기 id로) — 같은 커밋에서 화면의 리다이렉트(`/docker` → 첫 탭)가 주소를 이미 옮겼으면 그 옛 주소는 건드리지 않고 다음 주소에 붙인다. 노드 목록을 받았는데 없는 서버면 지운다 — 판정은 가장 최근 요청의 답만 하고, 이미 보여 준 목록보다 오래된 답은 버린다(폴링·서랍 열기·`sfpanel:cluster-changed`의 답은 순서 없이 온다) | `ApiClient.setCurrentNode` — 호출: `useServerScopeState`(셸), `adoptUrlNode`(`main.tsx`, 첫 그리기 전) |
| `sfpanel-cluster-local-id` | 접속 중인 서버의 클러스터 id 캐시(마지막 `/cluster/status`의 `local_id`) — 다음 로드가 답을 받기 전에 주소의 자기 id를 접속 중인 서버(`null`)로 읽는다. 선택 저장소가 아니다. 단일 서버면 지운다 | `Layout.tsx`(쓰기), `lib/serverScope.ts` `LOCAL_ID_KEY` |
| `sfpanel_language` | i18next 선택 언어 | `Settings.tsx`, i18next detector |
| `sfpanel-sidebar-collapsed` | 사이드바 접기 상태 | `Layout.tsx` |
| `sfpanel-cluster-mode` | 마지막으로 안 클러스터 모드(`true`/`false`) — 새로고침 때 `/cluster/status` 답 전에 맞는 사이드바를 그린다 | `Layout.tsx` |
| `sfpanel-theme` | (v0.53.0) 테마 선호 (light/dark/system) | `lib/theme.ts` |
| `sfpanel_terminal_active:<node>` | (v0.53.0) 터미널 활성 항목 `tmux:<id>` / `pty:<id>` — 노드별 네임스페이스(`<node>` = nodeId 또는 `local`). 옛 `sfpanel_terminal_tabs:<node>`(임시 탭 목록)는 더 이상 쓰지 않고 페이지를 열 때 지운다 | `Terminal.tsx` |
| `sfpanel_terminal_fontsize` | 터미널 글꼴 크기 (전역, 노드 무관) | `Terminal.tsx` |
| `sfpanel-cluster-tree-collapsed` / `sfpanel-cluster-menu-collapsed` / `sfpanel-cluster-selection` | 예전 클러스터 트리의 접힘·선택 상태 — 더 읽지 않고 부팅 때 지운다(`RETIRED_KEYS`) | `lib/serverScope.ts` `adoptUrlNode` |
| `sfpanel-running-folded` | 실행 현황(데이터센터 범위)에서 접은 노드 구역의 노드 ID JSON 배열 | `pages/running/useRunningBoard.ts` |
| `sfpanel-running-view` | 실행 현황의 보기(`board` \| `canvas`, 없으면 보드). 예전 값 `network`·`rack`은 실행 현황이 `/map`·`/map/rack`으로 보내고, 구성도가 열리면 `board`로 고친다 | `pages/running/useRunningBoard.ts` `useRunningView`·`useMovedView`·`settleMovedView` (판정은 `lib/running.ts` `readRunningView`) |
| `sfpanel-running-canvas:cluster` / `sfpanel-running-canvas:node:<id>` | 캔버스에서 옮긴 상자의 자리 `{노드 ID: {x, y}}` (범위마다 키 하나, "자동 정렬"이 지운다) | `pages/running/canvas/RunningCanvas.tsx` |
| `sfpanel-tree-collapsed` | 예전 트리에서 접은 구역 — 더 읽지 않고 부팅 때 지운다(`RETIRED_KEYS`) | `lib/serverScope.ts` `adoptUrlNode` |
| `sfpanel_file_path` | 파일 관리자 마지막 경로 | `Files.tsx` |

---

## API 클라이언트 (`lib/api.ts`)

- **싱글턴 패턴**: 파일 하단에서 `export const api = new ApiClient()`로 단일 인스턴스만 공개
- **80+ 메서드** — auth / system / docker / files / network / disk / firewall / logs / packages / cluster 영역별 그룹화
- **자동 주입**: 모든 요청에 `Authorization: Bearer <token>` 헤더와 (클러스터 모드인 경우) `?node=<id>` 쿼리 파라미터 자동 삽입
- **타임아웃**: 30초 기본 (`AbortController`), 메서드별 재정의 가능
- **실패 처리**: `{success:false, error:{code,message}}` 응답은 Error로 throw — 각 페이지가 toast로 표시
- **SSE 헬퍼**: `readSSEStream(url, body, onEvent)` — `fetch`로 POST 후 `ReadableStream`을 라인 단위 파싱, 종료 마커(`[DONE]` 또는 `step:complete`)에서 resolve
- **WebSocket URL 빌더**: `buildWsUrl(path)` — `ws:`/`wss:` 자동 결정 + 토큰 + 노드 ID 병합
- **파일 다운로드/업로드**: `downloadBackup()`(Blob), `restoreBackup()`(FormData)

---

## 빌드 & 번들링

### Vite 설정 (`web/vite.config.ts`)

- 플러그인: `@vitejs/plugin-react`, `@tailwindcss/vite` (Tailwind v4 JIT), `vite-plugin-pwa`
- **수동 청크** (5개):
  - `react-vendor` — react, react-dom, react-router(-dom)
  - `ui-vendor` — cva, clsx, tailwind-merge
  - `xterm` — xterm + 애드온
  - `i18n` — i18next 계열
  - `uplot` — 시계열 차트
  - **monaco는 의도적으로 수동 청크에서 제외** (v0.55.0): 명명 청크로 강제하면 rolldown이 공유 심볼을 eager entry로 끌어와 3.6MB 에디터가 첫 페인트에 포함됨. 기본 청킹에 맡겨 lazy Files/DockerStacks 청크에 편승
- 경고 한계: 1000KB
- **Monaco 슬림 임포트** (v0.49.0): `web/src/lib/monaco.ts`가 `monaco-editor` 배럴 대신 편집기 API + 언어 allowlist만 로드 (TS 언어 서비스의 ~6.9MB ts.worker 제거). monaco-editor 0.56부터 `exports` 맵이 예전 `esm/vs/...` 경로를 막아, 0.56이 공식으로 낸 진입점을 쓴다 — `monaco-editor/editor`, 편집기 기능 전부 `monaco-editor/features/register.all`(JSON 서비스가 더는 함께 싣지 않아, 없으면 YAML·셸 편집기에 찾기·접기·주석·문맥 메뉴가 없다), JSON·CSS·HTML 서비스 `languages/features/<언어>/register`, 구문 강조 `languages/definitions/<언어>/register`, 작업자는 `languages/features/<언어>/<언어>.worker.js`와 `editor/editor.worker.js`. **(v0.54.0)** 로그인 페이지 entry에서도 Monaco 제외.
- **PWA**: 서비스워커 자동 생성(autoUpdate, skipWaiting/clientsClaim). 새 빌드의 워커가 열린 탭을 넘겨받으면(`controllerchange`) 탭은 바로 새로고침하지 않고 `lib/newVersion.ts`가 때를 고른다: 다른 화면을 여는 순간이나, 탭이 보이지 않는 동안(그 화면의 칸에 무언가 입력했으면 — 검색 칸과 터미널은 빼고 — 다음 화면까지 기다린다). `pageHold`가 붙들려 있으면 그 뒤로 미루고, 글 때문이면 구석에 `패널이 새 버전으로 바뀌었어요 [새로고침]`(`NewVersionChip`)을 띄운다. 옛 빌드의 조각이 서버에 없어 화면을 못 불러오면(`vite:preloadError`) 10초에 한 번만 새로고침하고, 붙들려 있으면 오류 화면에 맡긴다. **(v0.54.0)** `manifest: false` — 수기 `public/manifest.json` 단일 매니페스트만 배포(자동 생성 `manifest.webmanifest` 비활성). 캐시 포함 — `*.css/html/ico/png/svg/woff2`, `assets/*.js`. 캐시 제외(globIgnores) — Monaco/xterm/언어 워커류는 네트워크 전용이며, **(v0.55.0)** rolldown ≥1.1의 청크 개명(`monaco-*` → `editor.api2-*`)도 ignore 패턴에 반영, monaco-editor 0.57의 `editor.api-*`도 같은 패턴(`editor.api*-*`)으로. 실행 현황의 캔버스 청크(`RunningCanvas-*.js/.css`, `@xyflow/react` 포함)도 제외 — 캔버스를 고를 때만 받는다. 청크 이름이 또 바뀌어 편집기가 캐시에 들어가면 빌드 뒤 `web/scripts/check-precache.mjs`(CI)가 미리 캐시 3.5 MiB 예산으로 실패한다

### 빌드 출력

- `web/dist/` — 약 **9.6 MB** (v0.49.0 Monaco 슬림화 이후; 이전 ~16 MB)
- Go 바이너리: `web.go`의 `//go:embed all:web/dist`로 전체 통합 → 단일 실행 파일 (~33 MB)

### Dev 서버 포트

- Vite: `:5173` (HMR)
- 백엔드 API/WS: `:3628` (config 기본값, 프로덕션 `install.sh`도 동일)

### 린트/타입체크/테스트

- ESLint 9 flat config + `typescript-eslint` + `eslint-plugin-react-hooks` + `eslint-plugin-react-refresh`
- 타입 체크: `tsc -b` (빌드 전)
- **Playwright e2e 스위트 존재** (v0.43.0) — 저장소 루트 `e2e/` (`@playwright/test`, web과 별도 package.json). CI에서 단일 노드 스모크(`e2e-smoke` job)를 실행하고, 2-노드 클러스터·스택 마이그레이션 spec은 env-gated로 별도 실행. **Vitest 등 단위 테스트는 여전히 없음** — 컴포넌트 단위 검증은 수동 브라우저 테스트 또는 백엔드 `make test`에 의존.

---

## Android 앱 브리지 (`lib/panelBridge.ts`)

Android 앱(0.2.0 이상)은 앱 제목과 `전체 기능` 시트를 패널이 페이지에 내놓는 값으로 그린다. 웹과 앱 사이의 유일한 계약이라, 바꿀 때는 아래의 "앱이 읽는 방식"을 함께 본다 — 앱 쪽 테스트는 웹의 변경을 잡지 못하고, 맞지 않는 값은 조용히 앱 자체의 목록으로 돌아갈 뿐이다.

- **게시**: `Layout`이 로그인한 동안 `window.__sfpanel = { v: 1, server, nav }`를 둔다(`buildBridge` → `publishBridge`). 모드(`clusterEnabled`), 지금 서버의 id·이름·종류(`kind`), `selected`, 화면 언어가 바뀔 때 새로 쓴다 — 폴링마다 새 객체로 오는 노드 목록 자체는 다시 쓰는 이유가 아니다. 탭 제목을 쓰는 효과보다 먼저 선언한 레이아웃 효과라, 제목이 바뀌는 순간 그 제목과 같은 커밋의 브리지가 이미 놓여 있다(앱은 제목이 바뀔 때 읽는다). `Layout`이 사라지면(로그아웃) 지운다 — 이벤트는 없다.
- **`server`**: `{ name, role: 'manager' | 'agent' | null, attached }`. 클러스터에서 노드 목록에 지금 서버(`useServerScope().current`)가 있을 때의 그 서버다 — `role`은 `kind`가 `agent`면 `'agent'`, 아니면 `'manager'`, `attached`는 접속 중인 서버일 때(`selected === null`) `true`. 단일 서버, 그리고 노드 목록 전이나 목록에 그 서버가 없을 때는 `null`. `role: null`은 계약이 허용하지만 웹은 보내지 않는다.
- **`nav`**: `[{ group: 'server' | 'fleet' | 'tail', title, items: [{ label, path, tabs: [{ label, path }] }] }]` — 세 묶음이 이 순서로, 항목은 `navFor`(사이드바와 같은 레지스트리) 순서로, 탭은 전부(탭이 없는 항목은 `[]`). 라벨은 지금 화면 언어로 번역한 것. `title`은 클러스터면 `server` 묶음이 서버 이름(모르는 동안 `''`), `fleet`이 `모든 서버`, `tail`이 `''`이고, 단일 서버(그리고 모드를 아직 모르는 첫 방문)는 모두 `''`이며 메뉴는 단일 서버의 12개다. `path`는 같은 출처의 레지스트리 주소로 `/`로 시작하고 `?node=`를 달지 않는다 — 클러스터에서는 그 주소로 옮긴 뒤 셸이 replace로 붙인다(사이드바·탭 링크가 `href`로 미리 다는 것과 다르다).
- **`sfpanel:server`**(`SERVER_EVENT`): `server`가 바뀔 때 `window`에 보낸다. 직렬화해 비교하므로 첫 게시는 보내고, 라벨만 바뀐 메뉴나 같은 서버가 든 노드 목록을 다시 받은 것은 보내지 않는다. `detail`은 새 `server`(`null`일 수 있다). 앱은 이 이벤트를 듣지 않는다(JS 인터페이스가 없다).
- **`sfpanel:node-changed`**(`NODE_CHANGED`, `lib/nodeSelection.ts`): 페이지 안의 이벤트. 셸이 페이지가 작동하는 서버를 바꿀 때마다(서버 고르기, 다른 서버를 가리키는 주소, 노드 목록에 없는 서버 → 접속 중인 서버) `useServerScope`의 `select`가 `api.setCurrentNode` 바로 뒤에 `window`에 보낸다. `detail`은 `{ nodeId }` — 새 서버의 id, 접속 중인 서버면 그 서버 자신의 id(아직 모르면 `''`). `Layout`은 이를 듣고 페이지를 다시 마운트하고(`ErrorBoundary` 키) `/system/overview`를 다시 받으며, 셸의 범위는 `api.currentNode`를 다시 읽는다. 노드 목록을 기다리지 않고 바로 오므로 이름은 실려 있지 않다 — 이름이 필요한 쪽은 `sfpanel:server`나 범위의 `current`를 본다.
- **앱이 읽는 방식**(0.2.0 이상, `android/app/src/main/java/com/sfpanel/android/MainActivity.java`·`PanelNav.java`): `doUpdateVisitedHistory`·`onReceivedTitle`·`onPageFinished`에서, 그리고 `전체 기능` 시트를 열 때 `evaluateJavascript`로 읽는다(페이지 출처가 연결한 서버와 같을 때만; 시트는 열고 나서 온 답이 그린 것과 다르면 다시 그린다). `JavascriptInterface`는 없다. `v`가 1이 아니거나 `nav`가 없거나 비었으면 앱 자체의 15개 목록과 저장한 연결 이름으로 돌아간다. 라벨이 비었거나 경로가 규칙에 맞지 않는 항목·탭은 버리고, 남은 항목이 없는 묶음도 버린다. 따르는 경로는 `/`로 시작하되 `//`로 시작하지 않고 `\`와 제어 문자가 없는 문자열뿐이다. 그래서 모양은 늘어나기만 할 수 있다 — 필드를 빼거나 뜻을 바꾸는 변경은 `v`를 올린다.
- **앱이 늦게 아는 경우**: 주소도 제목도 바꾸지 않는 서버 변경(계정 설정 `/settings`에서 서버를 고를 때)은 다음 주소·제목 변경이나 시트를 열 때 앱에 닿는다. 브리지를 지울 때는 이벤트가 없지만, 로그아웃은 주소를 `/login`으로 바꾸므로 앱이 다시 읽는다.

---

## Desktop (Tauri 2)

`desktop/` 디렉토리 (`com.sfpanel.desktop`). Tauri 2 래퍼로 Windows/macOS/Linux 네이티브 앱 제공.

- **프론트엔드 주입**: `../../web/dist` (빌드 산출물)
- **dev URL**: `http://localhost:5173`
- **빌드 스크립트**:
  - `beforeDevCommand`: `cd ../web && npm run dev`
  - `beforeBuildCommand`: `cd ../web && npm run build`
- **윈도우**: 1280×800 기본, 최소 900×600, 중앙 정렬
- **CSP**: `connect-src 'self' http: https: ws: wss:`, `script-src 'self' 'unsafe-inline' https://cdn.jsdelivr.net`
- **플랫폼 산출물**: Windows `.exe`, macOS `.dmg` + `.app`, Linux `.deb` + `AppImage`
- **Tauri 감지**: 프론트엔드가 `window.__TAURI_INTERNALS__`를 검사하여 `api.isTauri` 플래그 설정. `TauriGuard`가 서버 URL 미설정 시 `/connect`로 리다이렉트
