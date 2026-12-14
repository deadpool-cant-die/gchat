package filter

var blocks = []rule{
	{"개인키", rx("(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|\\z)"), 0},
	{".env", rx("(?im)^(\\s*(?:export\\s+)?[A-Z0-9_]*(?:SECRET|TOKEN|KEY|PASSWORD|PASSWD|PWD)[A-Z0-9_]*\\s*=\\s*)(\\S.*)$"), 2},
	{"비밀번호", rx("(?i)((?:비밀\\s?번호|비번|패스워드|암호|password|passwd|\\bpwd?\\b)\\s*(?:[:：=]\\s*|[은는]\\s+(?=[^\\s가-힣]+(?:\\s|$|입니다|이에요|예요|에요|이요|이고|이며|이야|야|요|임))))([^\\s가-힣]+)"), 2},
	{"credential field", rx(`(?i)(\b(?:access_token|refresh_token|id_token|client_secret|api[_-]?key|password|token|secret)["']?\s*[:=]\s*["']?)(?!\(필터링)([^\s"',}]+)`), 2},
}
var links = []rule{
	{"URL 비밀(user:pass@)", rx("(://[^/\\s:@]+:)([^/\\s@]+)(@)"), 2},
	{"URL 비밀(쿼리)", rx("(?i)([?&#;][\\w.-]*(?:secret|token|key|sig|signature|passw(?:or)?d|credential|code)[\\w.-]*=)([^&\\s#]+)"), 2},
	{"URL 비밀(Slack 웹훅)", rx("(?i)(hooks\\.slack\\.com/(?:services|workflows|triggers)/)([^\\s?#]+)"), 2},
}
var plain = []rule{
	{"키 형식(Anthropic/OpenAI sk-)", rx("\\bsk-(?:ant-)?[A-Za-z0-9_-]{16,}"), 0},
	{"키 형식(GitHub)", rx("\\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github[_]pat_[A-Za-z0-9_]{20,})"), 0},
	{"키 형식(Slack xox)", rx("\\bxox[abpr]-[A-Za-z0-9-]{10,}"), 0},
	{"키 형식(Google AIza)", rx("\\bAIza[0-9A-Za-z_-]{30,}"), 0},
	{"키 형식(AWS AKIA)", rx("\\bAKIA[0-9A-Z]{16}\\b"), 0},
	{"키 형식(Google OAuth)", rx("\\b(?:GOCSPX-[A-Za-z0-9_-]{10,}|ya29\\.[A-Za-z0-9_-]{20,}|1//[A-Za-z0-9_-]{30,})"), 0},
	{"Bearer 토큰", rx("(?i)(\\bBearer\\s+)([A-Za-z0-9._~+/-]{8,}=*)"), 2},
	{"JWT", rx("\\beyJ[A-Za-z0-9_-]{5,}\\.[A-Za-z0-9_-]{5,}\\.[A-Za-z0-9_-]{5,}"), 0},
	{"인증번호", rx("(?i)((?:인증\\s?번호|인증\\s?코드|확인\\s?코드|보안\\s?코드|\\bOTP\\b|\\bcode\\b|코드)\\s*(?:[:：=]|[은는]|번호는)?\\s*)(\\d{4,8})(?!\\d)"), 2},
}
var URL = rx("https?://[^\\s<>\\\"']+")
var LONG = rx("(?<![\\w/+=-])[A-Za-z0-9_+=-]{32,}(?![\\w/+=-])")
var TOKEN = rx("(?<!\\S)[^\\s가-힣ㄱ-ㅎㅏ-ㅣ]{8,}(?!\\S)")
var DATE_OR_NUM = rx("^[\\d.,:/\\-+()원%]+$")
var CALL_HUMAN = rx("(사람|본인|실제사람|진짜사람|담당자)(을|를|좀|한테|이랑|으로|로)?(좀)?(불러|부르|연결|바꿔)(와|줘|줄래|주라|주세요|주실래요|주시겠어요|주십시오|주시면|달라|부탁드려요|부탁드립니다|부탁해요|부탁합니다|부탁|해줘|해주세요|해)?(요|주세요)?(?!서|다가|야지)(?=$|[^가-힣]|요|주세요|라고|달라)")
