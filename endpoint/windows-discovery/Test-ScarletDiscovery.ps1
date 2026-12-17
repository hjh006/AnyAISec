#requires -Version 5.1
[CmdletBinding()]
param([switch]$WindowsRoundTrip)

. (Join-Path $PSScriptRoot 'ScarletDiscovery.Common.ps1')
$scripts = Get-ChildItem -LiteralPath $PSScriptRoot -Filter '*.ps1' -File
foreach ($file in $scripts) {
  $tokens = $null
  $issues = $null
  [void][Management.Automation.Language.Parser]::ParseFile($file.FullName, [ref]$tokens, [ref]$issues)
  if ($issues.Count) { throw ('PowerShell parse failed in ' + $file.Name + ': ' + ($issues.Message -join '; ')) }
}

function Assert-DiscoveryRejects([scriptblock]$Operation, [string]$Label) {
  try { & $Operation | Out-Null }
  catch { return }
  throw ('Unexpectedly accepted: ' + $Label)
}

$testSid = 'S-1-5-21-101-202-303-1001'
$testArguments = '-File "C:\Fixture & Test\Invoke-ScarletDiscovery.ps1"'
[xml]$scheduled = New-ScarletDiscoveryTaskXml 'powershell.exe' $testArguments 'C:\Fixture & Test' $testSid
$scheduledTask = $scheduled.Task
if ($scheduledTask.Triggers.LogonTrigger.UserId -cne $testSid -or
    $scheduledTask.Triggers.TimeTrigger.Repetition.Interval -cne 'PT30M' -or
    [DateTimeOffset]$scheduledTask.Triggers.TimeTrigger.StartBoundary -lt [DateTimeOffset]::UtcNow.AddMinutes(29) -or
    $scheduledTask.Principals.Principal.LogonType -cne 'InteractiveToken' -or
    $scheduledTask.Principals.Principal.RunLevel -cne 'LeastPrivilege' -or
    $scheduledTask.Settings.MultipleInstancesPolicy -cne 'IgnoreNew' -or
    $scheduledTask.Actions.Exec.Arguments -cne $testArguments) {
  throw 'Discovery task schedule, session or argument escaping was lost.'
}

$profileJson = [ordered]@{
  origin = 'https://security.example.invalid:8443/'
  workspace = 'discovery-fixture'
  sourceId = 11
  sourceName = 'Synthetic fixture'
  environment = [ordered]@{
    SCARLET_OPERATIONS_TOKEN = 'synthetic-fixture-token'
    SCARLET_ENDPOINT_KEY_HEX = 'ab' * 32
    SCARLET_ENDPOINT_SCOPE = 'synthetic-scope'
    SCARLET_ENDPOINT_DEVICE_ID = 'synthetic-device-reference'
  }
}
function Convert-TestProfile {
  ConvertFrom-ScarletDiscoveryProfile ([Text.Encoding]::UTF8.GetBytes(($profileJson | ConvertTo-Json -Depth 3 -Compress)))
}

$profile = Convert-TestProfile
if ($profile.origin -cne 'https://security.example.invalid:8443') {
  throw 'Origin normalization mismatch.'
}
foreach ($badOrigin in @('http://localhost','https://x.invalid/api','https://x.invalid?','https://x.invalid/#','https://user@x.invalid','https://x.invalid\share')) {
  $profileJson.origin = $badOrigin
  Assert-DiscoveryRejects { Convert-TestProfile } $badOrigin
}
$profileJson.origin = $profile.origin
$profileJson.environment.ADDITIONAL = 'unrecognized'
Assert-DiscoveryRejects { Convert-TestProfile } 'extra environment field'
$profileJson.environment.Remove('ADDITIONAL')
$profileJson.environment.SCARLET_ENDPOINT_KEY_HEX = 'short'
Assert-DiscoveryRejects { Convert-TestProfile } 'malformed HMAC key'
$profileJson.environment.SCARLET_ENDPOINT_KEY_HEX = 'ab' * 32
$profileJson.sourceId = '11'
Assert-DiscoveryRejects { Convert-TestProfile } 'string source ID'
$profileJson.sourceId = 0
Assert-DiscoveryRejects { Convert-TestProfile } 'zero source ID'

$summaryJson = '{"version":1,"tools":["codex"],"skills":[{"name":"skill-123456789abcdef0123456789abcdef0","runtime":"codex"}],"processScan":"partial","skillScans":[{"runtime":"codex","status":"complete"},{"runtime":"cursor","status":"unavailable"}]}'
$summary = ConvertFrom-ScarletDiscoverySummary $summaryJson
if ($summary.tools.Count -ne 1 -or $summary.tools[0] -cne 'codex' -or $summary.skills[0].name -cne 'skill-123456789abcdef0123456789abcdef0' -or
    $summary.processScan -cne 'partial' -or $summary.skillScans[1].status -cne 'unavailable') {
  throw 'Discovery summary omitted reported names or coverage.'
}
$emptySummary = ConvertFrom-ScarletDiscoverySummary '{"version":1,"tools":[],"skills":[],"processScan":"unavailable","skillScans":[]}'
if ($emptySummary.tools.Count -or $emptySummary.skills.Count -or $emptySummary.processScan -cne 'unavailable') {
  throw 'Empty results must retain unavailable coverage.'
}
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $summaryJson.Replace('skill-123456789abcdef0123456789abcdef0', 'private/nested') } 'skill path'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $summaryJson.Replace('"codex"', '"codex.exe --flag"') } 'tool command line'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $summaryJson.Replace('"partial"', '"unknown"') } 'unknown coverage'
if ($summary.assets -or (Get-ScarletDiscoveryScopeArguments 'basic') -cne '' -or
    (Get-ScarletDiscoveryScopeArguments 'assets') -cne ' -ai-discovery-assets' -or
    (Get-ScarletDiscoveryScopeArguments 'model-settings') -cne ' -ai-discovery-assets -ai-discovery-model-settings') {
  throw 'Discovery authorization levels must be separate.'
}
Assert-DiscoveryRejects { Get-ScarletDiscoveryScopeArguments 'other' } 'unrecognized scope'
$assetJson = @'
{"version":1,"tools":["ollama","trae-cn","chatgpt"],"skills":[{"name":"skill-123456789abcdef0123456789abcdef0","runtime":"minimax"}],"skillScans":[{"runtime":"minimax","status":"complete"}],"processScan":"complete",
 "assets":{"agents":[{"id":"amazon-q","source":"vscode"}],"scans":[{"source":"vscode","status":"partial"},{"source":"ollama","status":"unavailable"},{"source":"lmstudio","status":"complete"}],
 "models":[{"source":"lmstudio","ref":"model-123456789abcdef0123456789abcdef0","kind":"embedding","format":"gguf","family":"private-fixture","path":"private-path"}]}}
'@
$expanded = ConvertFrom-ScarletDiscoverySummary $assetJson
if ($expanded.assets.models[0].kind -cne 'embedding' -or $expanded.assets.agents[0].id -cne 'amazon-q' -or
    $expanded.assets.scans.Count -ne 3 -or ($expanded | ConvertTo-Json -Depth 6) -match 'private-') {
  throw 'Local details must only retain known asset fields.'
}
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $assetJson.Replace('amazon-q', 'private-agent') } 'unknown agent'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $assetJson.Replace('lmstudio', 'private-path') } 'unknown source'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $assetJson.Replace('model-123456789abcdef0123456789abcdef0', 'model-private') } 'model name'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $assetJson.Replace('embedding', 'private-text') } 'unknown model type'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $assetJson.Replace('gguf', 'config') } 'model source mismatch'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $assetJson.Replace('partial', 'unavailable') } 'unavailable agent source'
$domesticJson = @'
{"version":1,"tools":["workbuddy","qclaw","chatglm"],"skills":[],"skillScans":[],"processScan":"complete",
 "assets":{"agents":[{"id":"workbuddy","source":"profile"}],
 "scans":[{"source":"profile","status":"complete"},{"source":"modelscope","status":"complete"},{"source":"settings","status":"partial"}],
 "models":[{"source":"modelscope","ref":"model-123456789abcdef0123456789abcdef0","kind":"text","format":"cache","family":"DeepSeek","provider":"DashScope","agent":"kimi"},
           {"source":"settings","ref":"model-223456789abcdef0123456789abcdef0","kind":"code","format":"config","family":"Qwen","provider":"DashScope","agent":"qwen"}]}}
'@
$reversed = $domesticJson | ConvertFrom-Json
[array]::Reverse($reversed.assets.models)
$settingsFirst = ConvertFrom-ScarletDiscoverySummary ($reversed | ConvertTo-Json -Depth 6 -Compress)
if ($settingsFirst.assets.models[0].agent -cne 'qwen' -or $settingsFirst.assets.models[1].agent -or
    $settingsFirst.assets.models[1].provider) { throw 'Settings labels leaked into the next cached model.' }
$domestic = ConvertFrom-ScarletDiscoverySummary $domesticJson
if ($domestic.tools.Count -ne 3 -or $domestic.assets.agents[0].id -cne 'workbuddy' -or
    $domestic.assets.models[0].family -cne 'DeepSeek' -or $domestic.assets.models[0].provider -or
    $domestic.assets.models[0].agent -or $domestic.assets.models[1].agent -cne 'qwen' -or
    $domestic.assets.models[1].family -cne 'Qwen' -or $domestic.assets.models[1].provider -cne 'DashScope' -or
    $toolLabels['workbuddy'] -notmatch '[\u4e00-\u9fff]' -or $familyLabels['Qwen'] -notmatch '[\u4e00-\u9fff]') {
  throw 'Chinese tool, family or provider names were lost or attributed to the wrong source.'
}
$kimi = ConvertFrom-ScarletDiscoverySummary $domesticJson.Replace('qwen','kimi').Replace('Qwen','Kimi').Replace('DashScope','Moonshot')
if ($kimi.assets.models[1].agent -cne 'kimi' -or $kimi.assets.models[1].provider -cne 'Moonshot') {
  throw 'Kimi Code settings lost their agent or provider.'
}
$unsafe = $domesticJson.Replace('Qwen', 'Qwen-private-fixture').Replace('DashScope', 'private-tenant').Replace('qwen', 'private-agent')
$filtered = ConvertFrom-ScarletDiscoverySummary $unsafe
if ($filtered.assets.models.Count -ne 2 -or $filtered.assets.models[1].provider -or $filtered.assets.models[1].family -or
    ($filtered | ConvertTo-Json -Depth 6) -match 'private-') { throw 'Unknown model labels were retained.' }
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $domesticJson.Replace('cache','config') } 'cache with config format'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $domesticJson.Replace('workbuddy','copilot') } 'extension as process'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary $domesticJson.Replace('workbuddy','work\u0000buddy') } 'invisible tool suffix'
$zeroWidth = ConvertFrom-ScarletDiscoverySummary $domesticJson.Replace('Qwen','Q\u0000wen').Replace('DashScope','Dash\u0000Scope')
if ($zeroWidth.assets.models[1].family -or $zeroWidth.assets.models[1].provider) { throw 'Unrecognized Unicode names were retained.' }
$acceptedAt = '2026-01-01T09:30:00+00:00'
$failedAt = '2026-01-01T10:00:00+00:00'
$oldStatus = ConvertFrom-ScarletDiscoveryStatus ('{"sourceId":11,"result":"accepted","completedAt":"' + $acceptedAt + '"}') 11
if ($oldStatus.lastSuccessfulAt -ne [DateTimeOffset]$acceptedAt -or $oldStatus.summary) {
  throw 'Legacy success timestamp was lost or acquired invented detail.'
}
$failedJson = '{"sourceId":11,"result":"failed","completedAt":"' + $failedAt + '","lastSuccessfulAt":"' + $acceptedAt + '","summary":' + $summaryJson + '}'
$failedRecord = ConvertFrom-ScarletDiscoveryStatus $failedJson 11
if ($failedRecord.completedAt -ne [DateTimeOffset]$failedAt -or $failedRecord.lastSuccessfulAt -ne [DateTimeOffset]$acceptedAt -or
    $failedRecord.summary.skills[0].name -cne 'skill-123456789abcdef0123456789abcdef0') {
  throw 'A failed attempt must still display the preceding successful report.'
}
$legacy = ConvertFrom-ScarletDiscoveryStatus ($failedJson.Replace('"version":1,','').Replace('skill-123456789abcdef0123456789abcdef0','legacy-private-fixture')) 11
if ($legacy.lastSuccessfulAt -ne [DateTimeOffset]$acceptedAt -or $legacy.summary) { throw 'Legacy names were copied forward or a valid timestamp was lost.' }
if ($null -ne (ConvertFrom-ScarletDiscoveryStatus $failedJson 12)) { throw 'A different source cannot share the local receipt.' }
$assetStatus = ConvertFrom-ScarletDiscoveryStatus ($failedJson.Replace($summaryJson, $assetJson)) 11
if ($assetStatus.summary.assets.models[0].kind -cne 'embedding') { throw 'Last successful asset details were lost.' }
$domesticStatus = ConvertFrom-ScarletDiscoveryStatus ($failedJson.Replace($summaryJson, $domesticJson)) 11
if ($domesticStatus.summary.assets.models[1].provider -cne 'DashScope') { throw 'Approved model details were lost on reload.' }
$many = $assetJson | ConvertFrom-Json
$many.skills = @($many.skills[0]) * 256
$many.assets.agents = @($many.assets.agents[0]) * 128
$many.assets.models = @($many.assets.models[0]) * 128
$manyStatus = [ordered]@{ sourceId = 11; result = 'accepted'; completedAt = $acceptedAt; summary = $many }
$large = ConvertFrom-ScarletDiscoveryStatus ($manyStatus | ConvertTo-Json -Depth 5 -Compress) 11
if ($large.summary.skills.Count -ne 256 -or $large.summary.assets.models.Count -ne 128 -or
    $large.summary.assets.agents.Count -ne 128 -or $large.summary.assets.models[127].format -cne 'gguf') {
  throw 'Expanded results did not survive status serialization.'
}
$many.assets.models += $many.assets.models[0]
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary ($many | ConvertTo-Json -Depth 5 -Compress) } 'too many models'
Assert-DiscoveryRejects { ConvertFrom-ScarletDiscoverySummary ($assetJson + (' ' * 131072)) } 'oversized summary'

if ($WindowsRoundTrip) {
  Assert-ScarletDiscoverySession
  $testRoot = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) ('ScarletDiscoveryTest-' + [Guid]::NewGuid().ToString('N'))
  function Get-ScarletDiscoveryRoot { $testRoot }
  try {
    [void](Initialize-ScarletDiscoveryRoot)
    if ((Get-ScarletDiscoveryScope $testRoot 11) -cne 'basic') { throw 'Unexpected discovery scope before authorization.' }
    Write-ScarletDiscoveryBytes (Join-Path $testRoot 'scope.txt') ([Text.Encoding]::ASCII.GetBytes('11/model-settings'))
    if ((Get-ScarletDiscoveryScope $testRoot 11) -cne 'model-settings' -or (Get-ScarletDiscoveryScope $testRoot 12) -cne 'basic') {
      throw 'Additional permissions must match the enrolled source.'
    }
    Save-ScarletDiscoveryProfile $testRoot $profile
    $loaded = Get-ScarletDiscoveryProfile $testRoot
    if ($loaded.environment.SCARLET_OPERATIONS_TOKEN -cne $profile.environment.SCARLET_OPERATIONS_TOKEN) {
      throw 'CurrentUser DPAPI round trip failed.'
    }
    $stored = Read-ScarletDiscoveryBytes (Join-Path $testRoot 'profile.dpapi') 16384
    if ([Text.Encoding]::UTF8.GetString($stored).Contains($profile.environment.SCARLET_OPERATIONS_TOKEN)) {
      throw 'Enrollment token was stored as plaintext.'
    }
    Save-ScarletDiscoveryProfile $testRoot $profile
    if ((Get-ScarletDiscoveryProfile $testRoot).sourceId -ne 11) { throw 'Atomic profile replacement failed.' }
  } finally {
    if ([IO.Directory]::Exists($testRoot)) { [IO.Directory]::Delete($testRoot, $true) }
  }
}

Write-Output 'Discovery syntax, profile and employee report validation passed.'
if ($WindowsRoundTrip) { Write-Output 'Windows CurrentUser DPAPI and private-file replacement passed.' }
