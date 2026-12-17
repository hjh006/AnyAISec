#requires -Version 5.1
[CmdletBinding(DefaultParameterSetName='Enroll')]
param(
  [Parameter(Mandatory=$true,ParameterSetName='Enroll')][string]$ExpectedOrigin,
  [Parameter(ParameterSetName='Enroll')][string]$ProfilePath,
  [Parameter(ParameterSetName='Enroll')][switch]$Schedule,
  [Parameter(ParameterSetName='Enroll')][switch]$ReplaceProfile,
  [Parameter(ParameterSetName='Enroll')][switch]$ConsumeProfile,
  [Parameter(ParameterSetName='Enroll')][switch]$DiscoverAssets,
  [Parameter(ParameterSetName='Enroll')][switch]$DiscoverModelSettings,
  [Parameter(Mandatory=$true,ParameterSetName='Stop')][switch]$StopSchedule,
  [Parameter(Mandatory=$true,ParameterSetName='Remove')][switch]$Uninstall
)

. (Join-Path $PSScriptRoot 'ScarletDiscovery.Common.ps1')
Assert-ScarletDiscoverySession
if ($DiscoverModelSettings -and -not $DiscoverAssets) { throw 'Model settings require explicit asset authorization.' }
if (-not ($StopSchedule -or $Uninstall)) { $origin = Get-ScarletDiscoveryOrigin $ExpectedOrigin }
if ($ConsumeProfile -and -not $ProfilePath) { throw 'Specify the enrollment file to consume.' }
$root = Initialize-ScarletDiscoveryRoot
$lockPath = Join-Path $root 'collection.lock'
$deadline = [DateTime]::UtcNow.AddSeconds(15)
$lock = $null
do {
  try { $lock = [IO.File]::Open($lockPath, 'OpenOrCreate', 'ReadWrite', 'None') }
  catch [IO.IOException] {
    if ([DateTime]::UtcNow -ge $deadline) { throw 'Discovery is running. Retry installation after collection finishes.' }
    Start-Sleep -Milliseconds 250
  }
} until ($lock)

$profile = $null
$enrollment = $null
$registered = $false
$profileChanged = $false
$taskName = Get-ScarletDiscoveryTaskName
$powershell = Join-Path $PSHOME 'powershell.exe'
$console = Join-Path $root 'Show-ScarletDiscovery.ps1'
$link = Join-Path ([Environment]::GetFolderPath('Programs')) 'Scarlet Plume AI Discovery.lnk'
$linkArguments = '-NoProfile -STA -WindowStyle Hidden -File "' + $console + '"'
$collection = Join-Path $root 'Invoke-ScarletDiscovery.ps1'
$arguments = '-NoProfile -NonInteractive -WindowStyle Hidden -File "' + $collection + '"'
$task = $null
try {
  if ($Schedule -or $StopSchedule -or $Uninstall) {
    try { $task = Get-ScheduledTask -TaskName $taskName -TaskPath '\' -ErrorAction Stop }
    catch { if ($_.CategoryInfo.Category -ne 'ObjectNotFound') { throw } }
    if ($task -and (@($task.Actions).Count -ne 1 -or $task.Actions[0].Execute -ne $powershell -or
        $task.Actions[0].Arguments -ne $arguments -or $task.Actions[0].WorkingDirectory -ne $root)) {
      throw 'An unrelated scheduled task uses the discovery name.'
    }
  }
  if ($StopSchedule -or $Uninstall) {
    if ($task) { Unregister-ScheduledTask -TaskName $taskName -TaskPath '\' -Confirm:$false }
    if ($Uninstall) {
      if ([IO.File]::Exists($link)) {
        $shell = New-Object -ComObject WScript.Shell
        $shortcut = $shell.CreateShortcut($link)
        if ($shortcut.TargetPath -eq $powershell -and $shortcut.Arguments -eq $linkArguments) { [IO.File]::Delete($link) }
      }
      foreach ($name in @('scope.txt','profile.dpapi','status.json','Invoke-ScarletDiscovery.ps1','Show-ScarletDiscovery.ps1',
          'ScarletDiscovery.Common.ps1','scarlet-endpoint-agent-windows-amd64.exe','scarlet-endpoint-agent-windows-arm64.exe')) {
        $path = Join-Path $root $name
        if ([IO.File]::Exists($path)) {
          Assert-ScarletDiscoveryPrivate $path
          [IO.File]::Delete($path)
        }
      }
    }
    return
  }
  $installed = Join-Path $root 'profile.dpapi'
  if ([IO.File]::Exists($installed)) { $profile = Get-ScarletDiscoveryProfile $root }
  if ($ProfilePath) {
    $ProfilePath = Assert-ScarletDiscoveryLocalPath $ProfilePath
    Assert-ScarletDiscoveryPrivate $ProfilePath -Enrollment
    $enrollment = Read-ScarletDiscoveryBytes $ProfilePath 8192
    $next = ConvertFrom-ScarletDiscoveryProfile $enrollment
    if ($next.origin -cne $origin) { throw 'The enrollment profile uses a different HTTPS origin.' }
    if ($profile -and -not $ReplaceProfile -and
        ($profile.origin -cne $next.origin -or $profile.workspace -cne $next.workspace -or $profile.sourceId -ne $next.sourceId)) {
      throw 'The installed profile belongs to another source. Confirm the replacement explicitly.'
    }
    $profileChanged = -not $profile -or ($profile | ConvertTo-Json -Depth 3 -Compress) -cne ($next | ConvertTo-Json -Depth 3 -Compress)
    $profile = $next
  }
  if (-not $profile) { throw 'An individually provisioned enrollment profile is required for first installation.' }
  if ($profile.origin -cne $origin) { throw 'The installed profile uses a different HTTPS origin.' }

  $agent = Get-ScarletDiscoveryBinaryName
  $files = @('ScarletDiscovery.Common.ps1','Invoke-ScarletDiscovery.ps1','Show-ScarletDiscovery.ps1',$agent)
  foreach ($name in $files) {
    $source = Join-Path $PSScriptRoot $name
    $item = Get-Item -LiteralPath $source
    if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Discovery package file is invalid.' }
    $target = Join-Path $root $name
    if ([IO.File]::Exists($target)) {
      Assert-ScarletDiscoveryPrivate $target
      if ((Get-FileHash -LiteralPath $source).Hash -eq (Get-FileHash -LiteralPath $target).Hash) { continue }
    }
    $contents = Read-ScarletDiscoveryBytes $source 67108864
    # Preserve the administrator's authorization requirement for public scripts.
    $zone = Get-Item -LiteralPath $source -Stream Zone.Identifier -ErrorAction SilentlyContinue
    $zoneData = if ($zone) { Get-Content -LiteralPath $source -Stream Zone.Identifier -Raw }
    Write-ScarletDiscoveryBytes $target $contents $zoneData
  }
  $scope = if ($DiscoverModelSettings) { 'model-settings' } elseif ($DiscoverAssets) { 'assets' } else { 'basic' }
  $scopePath = Join-Path $root 'scope.txt'
  $scopeChanged = $scope -cne (Get-ScarletDiscoveryScope $root $profile.sourceId)
  if ($profileChanged -or $scopeChanged) {
    # Revoke before replacing a profile, even if the next write is interrupted.
    if ([IO.File]::Exists($scopePath)) {
      Assert-ScarletDiscoveryPrivate $scopePath
      [IO.File]::Delete($scopePath)
    }
    $lastStatus = Join-Path $root 'status.json'
    if ([IO.File]::Exists($lastStatus)) {
      Assert-ScarletDiscoveryPrivate $lastStatus
      [IO.File]::Delete($lastStatus)
    }
    if ($profileChanged) { Save-ScarletDiscoveryProfile $root $profile }
    if ($scope -cne 'basic') {
      Write-ScarletDiscoveryBytes $scopePath ([Text.Encoding]::ASCII.GetBytes("$($profile.sourceId)/$scope"))
    }
  }
  if ($ConsumeProfile) {
    $staged = Read-ScarletDiscoveryBytes $ProfilePath 8192
    $sha256 = [Security.Cryptography.SHA256]::Create()
    try {
      if ([BitConverter]::ToString($sha256.ComputeHash($staged)) -cne
          [BitConverter]::ToString($sha256.ComputeHash($enrollment))) {
        throw 'The enrollment file changed during installation and was retained.'
      }
      [IO.File]::Delete($ProfilePath)
    } finally {
      $sha256.Dispose()
      [Array]::Clear($staged, 0, $staged.Length)
    }
  }
  $shell = New-Object -ComObject WScript.Shell
  $shortcut = $shell.CreateShortcut($link)
  $shortcut.TargetPath = $powershell
  $shortcut.Arguments = $linkArguments
  $shortcut.WorkingDirectory = $root
  $shortcut.Description = 'Scarlet Plume endpoint AI discovery'
  $shortcut.Save()

  if ($Schedule -and -not $task) {
    $taskXml = New-ScarletDiscoveryTaskXml $powershell $arguments $root (Get-ScarletDiscoverySid)
    Register-ScheduledTask -TaskName $taskName -TaskPath '\' -Xml $taskXml | Out-Null
    $registered = $true
  }
} finally {
  if ($null -ne $enrollment) { [Array]::Clear($enrollment, 0, $enrollment.Length) }
  $lock.Dispose()
}
if ($Schedule -and ($registered -or $profileChanged -or $scopeChanged) -and (-not $task -or $task.State -ne 'Disabled')) {
  # Registering the logon trigger cannot cover a session that has already started.
  Start-ScheduledTask -TaskName $taskName -TaskPath '\'
}
[pscustomobject]@{ InstallDirectory = $root; TaskName = $taskName; TaskRegistered = $registered; ProfileChanged = $profileChanged; Scope = $scope }
