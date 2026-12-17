#requires -Version 5.1
[CmdletBinding()]
param(
  [Parameter(Mandatory=$true)][string]$ExpectedOrigin,
  [switch]$DiscoverAssets,
  [switch]$DiscoverModelSettings
)

. (Join-Path $PSScriptRoot 'ScarletDiscovery.Common.ps1')
Assert-ScarletDiscoverySession
$privateInbox = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'ScarletPlumeEnrollment\discovery-profile.json'
$installedProfile = Join-Path (Get-ScarletDiscoveryRoot) 'profile.dpapi'
$parameters = @{
  ExpectedOrigin = $ExpectedOrigin; Schedule = $true
  DiscoverAssets = $DiscoverAssets; DiscoverModelSettings = $DiscoverModelSettings
}
if ([IO.File]::Exists($privateInbox)) {
  $parameters.ProfilePath = $privateInbox
  $parameters.ConsumeProfile = $true
} elseif (-not [IO.File]::Exists($installedProfile)) {
  Write-Warning 'Discovery enrollment is pending for this Windows user.'
  return
}

try {
  & (Join-Path $PSScriptRoot 'Install-ScarletDiscovery.ps1') @parameters | Out-Null
} catch {
  Write-Error 'Discovery deployment failed for this Windows user. Check the package, source provisioning, and Task Scheduler permissions.'
}
