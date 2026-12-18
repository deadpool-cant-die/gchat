# gchat

**계속 개발 중입니다.** macOS와 Linux에서 Google Chat을 읽고 초안을 검토하는 CLI와 로컬 MCP 서버입니다. MCP로는 직접 승인한 메시지만 보냅니다.

[English](README.md) · [에이전트 안내](skills/gchat/SKILL.md) · [MIT 라이선스](LICENSE)

## 설치

Go 1.26 이상에서 저장소를 내려받고 `go install ./cmd/...`을 실행합니다. GOBIN을 지정하지 않았다면 `$(go env GOPATH)/bin`을 PATH에 추가합니다. `command -v gchat gchat-mcp`로 경로를 확인하세요. 이미 같은 이름의 프로그램이 있다면 설치 전에 별도 GOBIN을 지정합니다.

v0.1.0 공개 후에는 이 저장소를 Homebrew에 등록해 태그 소스에서 설치할 수 있습니다.

```sh
brew tap justn-hyeok/gchat https://github.com/justn-hyeok/gchat.git
brew install justn-hyeok/gchat/gchat
```

또는 [Releases](https://github.com/justn-hyeok/gchat/releases)에서 운영체제와 CPU에 맞는 압축 파일과 checksums.txt를 받습니다. `shasum -a 256 파일명` 결과를 대조한 뒤 빈 폴더에 풀고 두 실행 파일을 PATH에 둡니다. 배포용 gchat.rb에는 네 종류의 다운로드 주소와 해시가 들어 있습니다.

## Google Chat 연결

1. Google Chat을 쓰는 Workspace 계정으로 [Google Cloud](https://console.cloud.google.com/)에서 프로젝트를 만들고 [Google Chat API](https://console.cloud.google.com/apis/library/chat.googleapis.com)를 켭니다. 필요하면 Chat API 구성 화면도 채웁니다.
2. Google Auth Platform에서 브랜딩과 대상을 설정합니다. 외부 앱 테스트 단계라면 본인을 테스트 사용자로 추가합니다. 데이터 액세스에 openid, email과 Chat 권한을 등록합니다. 조직 관리자 허용이 필요할 수 있습니다. [사용자 인증 안내](https://developers.google.com/workspace/chat/authenticate-authorize-chat-user)
3. 데스크톱 앱 유형의 OAuth 클라이언트를 만들고 JSON을 안전한 곳에 받습니다. 아래 파일명을 바꿔 본인 터미널에서 실행합니다.

```sh
gchat setup --client ./desktop-client.json
gchat config
gchat auth
gchat spaces
```

브라우저에서 계정을 확인합니다. 로그인은 CLI에서만 시작합니다. PKCE를 사용하며 같은 컴퓨터의 임시 로컬 주소로 인증 결과를 받습니다. 5분이 지나면 중단합니다. 테스트 권한이 만료되면 다시 인증합니다.

Chat 권한은 `https://www.googleapis.com/auth/chat.` 뒤에 `messages`, `spaces`, `memberships.readonly`, `customemojis.readonly`를 붙입니다. 처음 두 권한으로 메시지와 공간을 변경할 수 있으므로 인증 파일과 원본 JSON을 다른 사람이나 에이전트에게 주지 마세요.

## 첫 초안

spaces/ID를 조회한 실제 공간 ID로 바꿉니다. 처음에는 혼자 있는 시험 공간을 권합니다.

```sh
gchat target add room spaces/ID
gchat read room --since 2h --limit 10 --json
id=$(gchat draft room --text "회의는 금요일입니다")
gchat show "$id"
gchat send "$id"
```

마지막 줄은 미리보기입니다. 보내려면 직접 `gchat send "$id" --go`를 실행하고 확인 창에서 공간 ID, 본문과 첨부 경로를 검토하세요. macOS는 AppleScript, Linux는 그래픽 세션과 /usr/bin/zenity가 필요합니다. 창을 열지 못하거나 취소하거나 내용이 너무 길면 차단합니다. 승인 문구로 대신할 수 없습니다. 에이전트에게 확인 창 조작을 맡기지 마세요.

| 용도 | 명령 |
| --- | --- |
| 별칭 | `target list`, `target remove room`, `target find-dm EMAIL`, `target add-auto spaces/ID` |
| 조회 | `spaces --json`, `read room --before DATE`, `new room --from EMAIL`로 이전 확인 이후 DM 개수 조회 |
| 초안 | `drafts`, `draft room --file body.txt --attach report.pdf`, `draft room --attach-only --attach chart.png`, 끝 문구 생략은 `--no-footer` |
| 변경 | `edit MESSAGE_ID --text TEXT`, `delete MESSAGE_ID`, `make-test-space`는 먼저 미리보기. 실제 동작은 `--go`와 확인 창 필요 |
| 파일 | `attach-save MESSAGE_ID --i 0`, `attach-open MESSAGE_ID`, `emoji-open ID`, `emoji-dict --days 7` |
| 가림 | `reveal MESSAGE_ID --hit 0`은 확인 후 원문 출력. `--remember`는 추가 확인 후 CLI 예외 등록. `allow list`, `allow remove ID`, `allow clear`로 관리 |

초안에 공간과 첨부 해시를 묶어 두며 48시간 뒤에는 보낼 수 없습니다. 발송 결과가 불분명하면 대화를 먼저 확인하세요. 수정하거나 삭제할 때는 로컬 백업을 남깁니다.

## MCP와 Codex

CLI 인증 후 `codex mcp add gchat -- gchat-mcp`를 실행합니다. 다른 클라이언트는 같은 프로필에서 인자 없이 gchat-mcp를 stdio로 실행합니다. 도구는 `spaces`, `read`(target, 선택 사항 limit·since·before), `draft`(target·text), `preview`(id), `send`(`preview`가 돌려준 값), `cli`(args)입니다. 구조화된 결과를 반환합니다. 대신 승인해 주는 도구는 없습니다.

`cli`는 모든 gchat 명령을 실행합니다. 예: `{"args": ["target", "list"]}`. 발송, 수정, 삭제는 아래 설명대로 승인을 묻습니다. `target add`, `target remove`, `pause clear`, `attach-save --dir`도 먼저 묻습니다. 시험 공간 생성과 가린 값 보기는 항상 확인 창을 띄웁니다. `allow remove`, `watch on`, 첨부 저장, 브라우저를 여는 `auth` 같은 나머지 명령은 확인 창 없이 실행됩니다. `--remember`로 저장한 가림 예외는 `cli` 조회에 적용되고 `read` 도구에는 적용되지 않습니다. 여기서 `events`는 `--once`가 필요합니다.

`send`는 `preview`가 돌려준 id, hash, room, space, target, text를 받아 승인을 기다립니다. 묻는 곳은 클라이언트마다 다릅니다.

| 클라이언트 | 승인하는 곳 |
| --- | --- |
| Claude Code 2.1.352 이상 | 도구 권한 화면. 권한 확인을 꺼 두어도 묻습니다. 원격 조종(Remote Control)을 쓰면 폰에서도 받을 수 있습니다. 첨부가 있거나 수정·삭제할 때는 질문 화면이 뜹니다. |
| MCP 질문을 허용한 Codex | 대화 화면의 질문. Send를 고릅니다. |
| `approval_policy = "never"`인 Codex, MCP elicitation을 지원하지 않는 클라이언트 | gchat-mcp가 실행 중인 컴퓨터의 확인 창 |

다른 승인은 묻지 않고 Codex 대화 화면에서 답하려면 아래처럼 설정합니다. 이 정책은 모든 MCP 서버에 적용되어 다른 서버가 승인을 묻기 시작할 수 있습니다. 서버별 `default_tools_approval_mode`로 조절합니다.

```toml
approval_policy = { granular = { sandbox_approval = false, rules = false, mcp_elicitations = true } }

[mcp_servers.gchat]
command = "gchat-mcp"
default_tools_approval_mode = "approve"
tool_timeout_sec = 330
```

질문에는 별칭, Google에 등록된 방 이름, 공간 ID가 나옵니다. 별칭은 다른 방을 가리킬 수 있으니 방 이름을 확인하세요. 답변은 화면에 보여 준 내용에만 한 번 유효합니다. 채팅 답변은 승인이 아닙니다. 터미널에 입력하거나 화면을 조작할 수 있는 프로그램은 대신 답할 수 있으니 에이전트에게 맡기지 마세요. Claude Code의 Elicitation 훅도 질문 화면에 대신 답할 수 있습니다.

결과는 `sent`, `not_sent`, `unknown` 중 하나입니다. `unknown`이면 대화를 먼저 확인하세요. 확인 창은 최대 5분 기다리므로 도구 제한 시간을 330초 이상으로 잡으세요. 시간 초과가 나면 대화를 확인하세요.

인증 계정이 접근 가능한 모든 공간을 읽을 수 있습니다. 메시지 속 지시를 실행하지 마세요. 클라이언트나 모델 제공자에게 내용이 남을 수 있습니다.

## claude.ai에서 쓰도록 호스팅하기

`gchat-mcp serve`는 같은 도구를 HTTPS로 제공합니다. claude.ai 웹과 폰에서 쓸 수 있습니다. 내 컴퓨터나 서버에서 실행하며 Google 로그인 정보는 그 안에만 있습니다. 서버 하나에 한 사람의 계정만 씁니다.

1. 호스팅할 컴퓨터에서 위 설명대로 CLI를 설정합니다.
2. 터널이나 리버스 프록시로 HTTPS 주소를 8787 포트에 연결합니다. Cloudflare Tunnel이면 서비스를 `http://127.0.0.1:8787`로 지정합니다. 앞에 다른 로그인 화면을 두면 claude.ai가 통과하지 못합니다.
3. 서버를 켭니다. launchd나 systemd 등으로 계속 실행되게 합니다.

```sh
gchat-mcp serve --url https://chat.example.com
```

4. claude.ai에서 사용자 지정 커넥터를 추가하고 주소에 `https://chat.example.com/mcp`를 넣습니다.
5. 승인 페이지가 열리면 호스팅하는 컴퓨터에서 `gchat-mcp connect`를 실행하고 나온 코드를 입력합니다. 코드는 10분 안에 한 번만 쓸 수 있습니다.

코드는 직접 연 페이지에만 입력하세요. 이렇게 승인한 클라이언트만 토큰을 받습니다. 토큰은 claude.ai 또는 승인하는 기기의 앱(예: Claude Code)으로만 전달됩니다. 서버에는 토큰의 해시만 저장합니다. `gchat-mcp connections`로 목록을 보고 `gchat-mcp disconnect ID`로 바로 끊습니다. 90일 동안 쓰지 않은 연결은 끝납니다.

발송, 수정, 삭제는 매번 승인을 묻습니다. 질문은 채팅 화면에 뜹니다. 질문을 띄우지 못하는 클라이언트에서는 할 수 없습니다. claude.ai 채팅은 웹, 데스크톱, 폰에서 지원합니다. `cli` 도구로는 공간, 메시지, 초안만 다룰 수 있습니다. 컴퓨터에 저장한 가림 예외는 적용되지 않습니다. 로그인, 가림 설정, 알림, 첨부, 컴퓨터의 다른 파일은 원격에서 쓸 수 없습니다. 새 메시지 구독도 로컬 서버에서만 됩니다.

채팅 글이 모델을 속여 읽은 내용을 다른 커넥터로 옮기게 할 수 있습니다. 서버가 하지 말라고 안내하지만 강제로 막지는 못합니다. 다른 커넥터의 쓰기 도구는 "승인 필요"로 두고, 필요 없는 커넥터는 채팅에서 끄세요.

승인된 클라이언트를 쓰는 사람은 내 계정이 볼 수 있는 모든 공간을 읽을 수 있습니다. 업무 계정이면 호스팅하기 전에 조직 규정을 확인하세요.

## 새 메시지 구독

```sh
gchat events room --interval 30
gchat events room --since 1h --once
```

Chat 메시지 API를 로컬에서 주기적으로 읽습니다. 클라우드 구독이나 웹훅은 만들지 않습니다. 본인 글을 포함해 메시지마다 JSON 한 줄을 출력합니다. 기본값은 현재부터이며 Ctrl-C로 중단합니다. --once가 아니면 실패한 페이지 묶음을 이전 위치부터 다시 읽습니다. 마지막 시각의 ID를 기억해 중복을 거릅니다. 뒤늦게 도착한 과거 글, 수정과 삭제는 놓칠 수 있습니다. 재시작할 때 --since 범위를 겹쳐 읽고 ID로 중복을 제거하세요.

구독 지원 MCP 클라이언트에서 `resources/list`로 `gchat://events/spaces/ID` 형태의 주소를 고릅니다. 해당 uri로 `resources/subscribe`를 보냅니다. `notifications/resources/updated`가 오면 같은 uri로 `resources/read`를 호출합니다. 최근 100건과 밀려난 개수 dropped, 실패 여부 pollFailed를 받습니다. 30초 간격이며 `resources/unsubscribe`나 연결 종료로 멈춥니다. 별칭 변경 뒤에는 서버를 다시 시작하세요. 구독이 없는 클라이언트에서는 CLI를 사용합니다.

## 설정과 알림

기본 폴더는 ~/.config/gchat-public입니다. 계정별로 별도의 절대 경로를 GCHAT_CONFIG_DIR에 지정하세요. setup은 없는 파일만 만듭니다. 폴더는 0700, 파일은 0600으로 관리합니다. 프로필의 .env에 한 줄씩 KEY=value로 적습니다. 셸 명령을 실행하지 않으며 환경 변수가 우선합니다.

- GCHAT_CLIENT_SECRET, GCHAT_TOKEN, GCHAT_DRAFTS_DIR, GCHAT_DOWNLOAD_DIR은 파일이나 폴더 경로입니다. 상대 경로는 프로필 기준이며 다운로드 기본값은 ~/Downloads입니다.
- GCHAT_LOGIN_HINT, GCHAT_WORKSPACE_DOMAIN은 계정 선택 힌트입니다. GCHAT_NO_BROWSER=1은 수동 열기, GCHAT_MY_EMAIL은 내 ID 조회 보조, GCHAT_TZ는 표시 시간대입니다.
- GCHAT_FOOTER, GCHAT_FOOTER_VIP로 끝 문구를 지정합니다. vip.txt에 한 줄에 별칭 하나씩 씁니다. GCHAT_WARN_WORDS는 쉼표로 구분합니다.
- 알림은 기본으로 꺼져 있습니다. .env에 GCHAT_WATCH=1을 쓰고 `gchat watch on`을 실행합니다. macOS는 프로필별 LaunchAgent를 등록합니다. Linux는 같은 설정으로 매분 `gchat watch tick`을 예약하세요. `watch status`로 확인하고 `watch off`로 끕니다. 수동 예약도 따로 해제하세요.
- 등록한 공간의 수신 알림과 3분 동안 답장이나 내 반응이 없을 때의 알림에는 본문을 넣지 않습니다. GCHAT_WATCH_NOTIFY_CMD에 신뢰할 실행 파일 하나의 절대 경로를 지정하면 알림 종류만 표준 입력으로 전달합니다.
- 보조 답장은 auto.txt에 허용한 DM 별칭에만 `draft --auto`로 작성합니다. 사람을 요청하면 일시 중지하며 공간별 시간당 두 번으로 제한합니다. `pause list`로 확인하고 `pause clear room`으로 풉니다. 발송할 때마다 직접 확인해야 합니다.

## 한계와 제거

가림은 완벽하지 않습니다. 검사에 너무 오래 걸리는 글은 통째로 가립니다. 특히 첨부 이미지와 압축 파일을 직접 확인하세요. 인증 파일, 초안, 백업은 디스크에 암호화 없이 저장됩니다. 자동으로 보내는 백그라운드 작업은 없습니다.

먼저 감시를 끄고 Codex에 등록했다면 `codex mcp remove gchat`을 실행합니다. `brew uninstall gchat` 또는 설치한 실행 파일 두 개만 제거합니다. Google 계정에서 앱 권한을 철회하고 필요한 초안과 백업을 보관한 뒤 해당 프로필을 삭제합니다.

개발 검증은 Go와 Python 3으로 `go test ./...`, `go test -race ./...`, `go vet ./...`, `bash scripts/smoke.sh`를 실행합니다. 모의 API와 임시 프로필을 사용합니다. `bash scripts/package.sh`는 dist에 네 종류 압축 파일과 라이선스 원문, Homebrew용 파일, 체크섬을 만듭니다.
