#requires -Version 5.1
[CmdletBinding()]
param()

. (Join-Path $PSScriptRoot 'ScarletDiscovery.Common.ps1')
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
[Windows.Forms.Application]::EnableVisualStyles()

$root = $null
$profile = $null
try {
  Assert-ScarletDiscoverySession
  $root = Get-ScarletDiscoveryRoot
  Assert-ScarletDiscoveryPrivate $root
  $profile = Get-ScarletDiscoveryProfile $root
} catch {}

$form = [Windows.Forms.Form]::new()
$form.Text = '赤翎 · 我的设备采集'
$form.StartPosition = 'CenterScreen'
$form.Font = [Drawing.Font]::new('Microsoft YaHei UI', 9.5)
$form.AutoScaleDimensions = [Drawing.SizeF]::new(96, 96)
$form.AutoScaleMode = 'Dpi'
$form.ClientSize = [Drawing.Size]::new(696, 704)
$form.MinimumSize = [Drawing.Size]::new(612, 648)
$form.SuspendLayout()

# Enable DoubleBuffered on Form via reflection to prevent GDI+ flicker.
$doubleBufferedProp = [Windows.Forms.Control].GetProperty('DoubleBuffered', [Reflection.BindingFlags]'Instance,NonPublic')
if ($doubleBufferedProp) { $doubleBufferedProp.SetValue($form, $true, $null) }

$highContrast = [Windows.Forms.SystemInformation]::HighContrast
$dark = $false
if (-not $highContrast) {
  $appearance = Get-ItemProperty -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize' -Name AppsUseLightTheme -ErrorAction SilentlyContinue
  $dark = $null -ne $appearance -and $appearance.AppsUseLightTheme -eq 0
}

# Aligned with Apple Pro x AI Security console palette (apple-ai-console.css).
$theme = if ($dark) {
  @{
    paper = '#060911'; surface = '#0f1624'; detail = '#090f1c'; mastheadStart = '#111a2c'; mastheadEnd = '#0b1a34'
    edge = '#0a84ff'; teal = '#5ac8fa'; violet = '#bf9aff'; line = '#233147'; specular = '#2f4568'
    ink = '#f5f7fc'; muted = '#98a9c4'; accent = '#64b5ff'; selected = '#182c45'; primary = '#0a84ff'
    hover = '#3399ff'; good = '#34d399'; goodBg = '#102b27'; warn = '#fbbf24'; warnBg = '#302412'; accentBg = '#142744'
  }
} else {
  @{
    paper = '#f2f5fa'; surface = '#ffffff'; detail = '#f5f8fd'; mastheadStart = '#ffffff'; mastheadEnd = '#eaf2ff'
    edge = '#0071e3'; teal = '#0284c7'; violet = '#7c3aed'; line = '#d4dfee'; specular = '#ffffff'
    ink = '#0f172a'; muted = '#4e5f7a'; accent = '#0071e3'; selected = '#e6effe'; primary = '#0071e3'
    hover = '#0077ed'; good = '#057a55'; goodBg = '#e6f6ef'; warn = '#92400e'; warnBg = '#fef3dc'; accentBg = '#e8f1ff'
  }
}
if (-not $highContrast) {
  foreach ($key in @($theme.Keys)) { $theme[$key] = [Drawing.ColorTranslator]::FromHtml($theme[$key]) }
  $form.BackColor = $theme.paper
  $form.ForeColor = $theme.ink
}

function New-RoundedPath([Drawing.Rectangle]$Rect, [int]$Radius) {
  $path = [Drawing.Drawing2D.GraphicsPath]::new()
  $d = [Math]::Max(2, [Math]::Min($Radius * 2, [Math]::Min($Rect.Width, $Rect.Height)))
  $path.AddArc($Rect.X, $Rect.Y, $d, $d, 180, 90)
  $path.AddArc($Rect.Right - $d, $Rect.Y, $d, $d, 270, 90)
  $path.AddArc($Rect.Right - $d, $Rect.Bottom - $d, $d, $d, 0, 90)
  $path.AddArc($Rect.X, $Rect.Bottom - $d, $d, $d, 90, 90)
  $path.CloseFigure()
  return $path
}

$script:heroTone = 'accent'

function New-DiscoveryCard([int]$X, [int]$Y, [int]$Width, [int]$Height, [switch]$Hero) {
  $panel = [Windows.Forms.Panel]::new()
  $panel.Bounds = [Drawing.Rectangle]::new($X, $Y, $Width, $Height)
  $panel.ForeColor = $form.ForeColor
  if ($doubleBufferedProp) { $doubleBufferedProp.SetValue($panel, $true, $null) }
  if ($highContrast) {
    $panel.BorderStyle = 'FixedSingle'
  } else {
    $panel.BackColor = if ($Hero) { $theme.mastheadStart } else { $theme.surface }
    $panel.Tag = [bool]$Hero
    $panel.Add_Paint({
      param($sender, $e)
      $isHero = [bool]$sender.Tag
      $g = $e.Graphics
      $g.SmoothingMode = [Drawing.Drawing2D.SmoothingMode]::AntiAlias
      $rect = [Drawing.Rectangle]::new(0, 0, $sender.Width - 1, $sender.Height - 1)
      $radius = if ($isHero) { 16 } else { 14 }
      $path = New-RoundedPath $rect $radius
      try {
        $g.Clear($theme.paper)
        if ($isHero) {
          $grad = [Drawing.Drawing2D.LinearGradientBrush]::new($rect, $theme.mastheadStart, $theme.mastheadEnd, 22)
          try { $g.FillPath($grad, $path) } finally { $grad.Dispose() }
        } else {
          $fill = [Drawing.SolidBrush]::new($theme.surface)
          try { $g.FillPath($fill, $path) } finally { $fill.Dispose() }
        }

        # Specular top hairline
        $specPen = [Drawing.Pen]::new($(if ($isHero) { $theme.edge } else { $theme.specular }), 1.2)
        try {
          $g.DrawLine($specPen, 20, 1, [Math]::Max(22, $sender.Width - 21), 1)
        } finally { $specPen.Dispose() }

        # Border
        $borderPen = [Drawing.Pen]::new($theme.line, 1)
        try { $g.DrawPath($borderPen, $path) } finally { $borderPen.Dispose() }

        # Precision AI Security Shield Radar emblem on the right side of Hero
        if ($isHero -and $sender.Width -ge 420) {
          $toneColor = switch ($script:heroTone) {
            'good' { $theme.good }
            'warn' { $theme.warn }
            'teal' { $theme.teal }
            default { $theme.accent }
          }
          $cx = $sender.Width - 70
          $cy = 72
          $ringPen1 = [Drawing.Pen]::new([Drawing.Color]::FromArgb(72, $toneColor), 1.2)
          $ringPen1.DashPattern = [float[]]@(3, 4)
          $ringPen2 = [Drawing.Pen]::new([Drawing.Color]::FromArgb(105, $toneColor), 1.2)
          $arcPen = [Drawing.Pen]::new([Drawing.Color]::FromArgb(220, $toneColor), 2.2)
          $glowBrush = [Drawing.SolidBrush]::new([Drawing.Color]::FromArgb(30, $toneColor))
          $shieldPen = [Drawing.Pen]::new($toneColor, 1.8)
          try {
            $g.FillEllipse($glowBrush, $cx - 32, $cy - 32, 64, 64)
            $g.DrawEllipse($ringPen1, $cx - 40, $cy - 40, 80, 80)
            $g.DrawEllipse($ringPen2, $cx - 26, $cy - 26, 52, 52)
            $g.DrawArc($arcPen, $cx - 40, $cy - 40, 80, 80, -70, 95)
            $pts = [Drawing.PointF[]]@(
              [Drawing.PointF]::new($cx, $cy - 15),
              [Drawing.PointF]::new($cx + 13, $cy - 9),
              [Drawing.PointF]::new($cx + 13, $cy + 2),
              [Drawing.PointF]::new($cx, $cy + 15),
              [Drawing.PointF]::new($cx - 13, $cy + 2),
              [Drawing.PointF]::new($cx - 13, $cy - 9)
            )
            $g.DrawPolygon($shieldPen, $pts)
            $g.DrawLines($shieldPen, [Drawing.PointF[]]@(
              [Drawing.PointF]::new($cx - 5, $cy),
              [Drawing.PointF]::new($cx - 1, $cy + 4),
              [Drawing.PointF]::new($cx + 6, $cy - 4)
            ))
          } finally {
            $ringPen1.Dispose(); $ringPen2.Dispose(); $arcPen.Dispose(); $glowBrush.Dispose(); $shieldPen.Dispose()
          }
        }
      } finally { $path.Dispose() }
    })
    $panel.Add_Resize({ param($sender, $e) $sender.Invalidate() })
  }
  $form.Controls.Add($panel)
  return $panel
}

function New-DiscoveryLabel($Parent, [string]$Text, [int]$X, [int]$Y, [int]$Width, [int]$Height) {
  $control = [Windows.Forms.Label]::new()
  $control.Text = $Text
  $control.Bounds = [Drawing.Rectangle]::new($X, $Y, $Width, $Height)
  $control.Anchor = 'Top,Left,Right'
  $control.BackColor = [Drawing.Color]::Transparent
  $Parent.Controls.Add($control)
  return $control
}

# 1. Flagship AI Security Hero Card
$hero = New-DiscoveryCard 20 18 656 168 -Hero
$hero.Anchor = 'Top,Left,Right'
$statusBadge = New-DiscoveryLabel $hero '  ●  等待状态  ' 20 16 240 24
$statusBadge.Anchor = 'Top,Left'
$statusBadge.AutoSize = $true
$statusBadge.Padding = [Windows.Forms.Padding]::new(8, 3, 10, 3)
$statusBadge.Font = [Drawing.Font]::new($form.Font.FontFamily, 8.8, [Drawing.FontStyle]::Bold)

$title = New-DiscoveryLabel $hero '我的设备采集' 20 46 480 34
$title.Font = [Drawing.Font]::new($form.Font.FontFamily, 17, [Drawing.FontStyle]::Bold)
$purpose = New-DiscoveryLabel $hero '按授权检查本机 AI 工具、Skills 和模型线索，帮助单位盘点设备。' 20 84 496 36
$schedule = New-DiscoveryLabel $hero '' 20 122 510 20
$attempt = New-DiscoveryLabel $hero '' 20 142 510 20

# 2. Three-Card Bento Telemetry Row
$bentoY = 198
$bentoH = 84
$bentoGap = 12
$bentoW = 210
$toolsCard = New-DiscoveryCard 20 $bentoY $bentoW $bentoH
$toolsCard.Anchor = 'Top,Left'
$toolsCardTitle = New-DiscoveryLabel $toolsCard '运行中 AI 工具' 14 10 180 18
$toolsCardValue = New-DiscoveryLabel $toolsCard '—' 14 29 180 30
$toolsCardValue.Font = [Drawing.Font]::new($form.Font.FontFamily, 16, [Drawing.FontStyle]::Bold)
$toolsCardSub = New-DiscoveryLabel $toolsCard '等待首次报送' 14 60 180 18
$toolsCardSub.Font = [Drawing.Font]::new($form.Font.FontFamily, 8.2)

$skillsCard = New-DiscoveryCard (20 + $bentoW + $bentoGap) $bentoY $bentoW $bentoH
$skillsCard.Anchor = 'Top,Left'
$skillsCardTitle = New-DiscoveryLabel $skillsCard '已发现 Skills' 14 10 180 18
$skillsCardValue = New-DiscoveryLabel $skillsCard '—' 14 29 180 30
$skillsCardValue.Font = [Drawing.Font]::new($form.Font.FontFamily, 16, [Drawing.FontStyle]::Bold)
$skillsCardSub = New-DiscoveryLabel $skillsCard '等待首次报送' 14 60 180 18
$skillsCardSub.Font = [Drawing.Font]::new($form.Font.FontFamily, 8.2)

$schedCard = New-DiscoveryCard (20 + ($bentoW + $bentoGap) * 2) $bentoY ($bentoW + 2) $bentoH
$schedCard.Anchor = 'Top,Left,Right'
$schedCardTitle = New-DiscoveryLabel $schedCard '定时巡检' 14 10 180 18
$schedCardValue = New-DiscoveryLabel $schedCard '—' 14 29 180 30
$schedCardValue.Font = [Drawing.Font]::new($form.Font.FontFamily, 13.5, [Drawing.FontStyle]::Bold)
$schedCardSub = New-DiscoveryLabel $schedCard '登录时自动检查' 14 60 180 18
$schedCardSub.Font = [Drawing.Font]::new($form.Font.FontFamily, 8.2)

# 3. Segmented Report Explorer Card
$report = New-DiscoveryCard 20 294 656 254
$report.Anchor = 'Top,Bottom,Left,Right'
$report.TabIndex = 0
$section = New-DiscoveryLabel $report '最近一次成功报送明细' 18 14 292 24
$section.Font = [Drawing.Font]::new($form.Font.FontFamily, 11.5, [Drawing.FontStyle]::Bold)
$lastSuccess = New-DiscoveryLabel $report '' 18 40 292 20

function New-DiscoveryReportChoice([string]$Text, [int]$X, [int]$TabIndex) {
  $choice = [Windows.Forms.RadioButton]::new()
  $choice.Text = $Text
  $choice.Appearance = 'Button'
  $choice.TextAlign = 'MiddleCenter'
  $choice.Bounds = [Drawing.Rectangle]::new($X, 14, 101, 34)
  $choice.Anchor = 'Top,Right'
  $choice.TabIndex = $TabIndex
  if (-not $highContrast) {
    $choice.FlatStyle = 'Flat'
    $choice.FlatAppearance.BorderColor = $theme.line
    $choice.FlatAppearance.CheckedBackColor = $theme.selected
    $choice.FlatAppearance.MouseOverBackColor = $theme.selected
    $choice.ForeColor = $theme.accent
    $choice.BackColor = $theme.surface
  }
  $report.Controls.Add($choice)
  return $choice
}

$toolChoice = New-DiscoveryReportChoice 'AI 工具(&T)' 319 0
$skillChoice = New-DiscoveryReportChoice 'Skills (&S)' 427 1
$assetChoice = New-DiscoveryReportChoice '应用与模型(&A)' 535 2

$detail = [Windows.Forms.TextBox]::new()
$detail.Bounds = [Drawing.Rectangle]::new(18, 68, 618, 168)
$detail.Anchor = 'Top,Bottom,Left,Right'
$detail.Multiline = $true
$detail.ReadOnly = $true
$detail.BorderStyle = 'FixedSingle'
$detail.ScrollBars = 'Vertical'
$detail.TabIndex = 3
$report.Controls.Add($detail)

# 4. Privacy & Action Card
$scope = New-DiscoveryCard 20 560 656 126
$scope.Anchor = 'Bottom,Left,Right'
$scope.TabIndex = 1
$scopeTitle = New-DiscoveryLabel $scope '采集范围与隐私边界' 18 14 360 22
$scopeTitle.Font = [Drawing.Font]::new($form.Font.FontFamily, 11, [Drawing.FontStyle]::Bold)
$privacy = New-DiscoveryLabel $scope '报送工具名称、Skill 代号和检查状态。授权后可报送应用、扩展及模型特征。默认模型和服务商配置需单独授权。不报送对话、提示词、密钥或本机路径。' 18 40 618 38
$support = New-DiscoveryLabel $scope '有疑问？联系单位 IT 支持。' 18 88 380 22

$collect = [Windows.Forms.Button]::new()
$collect.Text = '现在检查并报送(&C)'
$collect.Bounds = [Drawing.Rectangle]::new(446, 78, 190, 36)
$collect.Anchor = 'Top,Right'
$collect.TabIndex = 0
$collect.Enabled = $null -ne $profile
$scope.Controls.Add($collect)

if (-not $highContrast) {
  foreach ($lbl in @($support, $privacy, $purpose, $schedule, $attempt, $lastSuccess, $toolsCardTitle, $toolsCardSub, $skillsCardTitle, $skillsCardSub, $schedCardTitle, $schedCardSub)) {
    $lbl.ForeColor = $theme.muted
  }
  $detail.BackColor = $theme.detail
  $detail.ForeColor = $theme.ink
  $collect.FlatStyle = 'Flat'
  $collect.FlatAppearance.BorderColor = $theme.primary
  $collect.FlatAppearance.MouseOverBackColor = $theme.hover
  $collect.BackColor = $theme.primary
  $collect.ForeColor = [Drawing.Color]::White
  $collect.Font = [Drawing.Font]::new($form.Font.FontFamily, 9.5, [Drawing.FontStyle]::Bold)
}
$form.ResumeLayout($false)

$script:toolText = ''
$script:skillText = ''
$script:assetText = ''
function Update-DiscoveryDetail {
  $text = if ($assetChoice.Checked) { $script:assetText } elseif ($skillChoice.Checked) { $script:skillText } else { $script:toolText }
  $name = if ($assetChoice.Checked) { '已报送的应用与模型' } elseif ($skillChoice.Checked) { '已报送的 Skills' } else { '已报送的 AI 工具' }
  $detail.AccessibleName = $name
  if ($detail.Text -cne $text) { $detail.Text = $text }
}
$toolChoice.Add_CheckedChanged({ if ($toolChoice.Checked) { Update-DiscoveryDetail } })
$skillChoice.Add_CheckedChanged({ if ($skillChoice.Checked) { Update-DiscoveryDetail } })
$assetChoice.Add_CheckedChanged({ if ($assetChoice.Checked) { Update-DiscoveryDetail } })
$toolChoice.Checked = $true

function Set-DiscoveryStatus([string]$Text, [string]$Tone = 'accent') {
  $statusBadge.Text = '●  ' + $Text
  $script:heroTone = $Tone
  if (-not $highContrast) {
    $statusBadge.ForeColor = $theme[$Tone]
    $statusBadge.BackColor = switch ($Tone) {
      'good' { $theme.goodBg }
      'warn' { $theme.warnBg }
      default { $theme.accentBg }
    }
  }
  $hero.Invalidate()
}

$assetSources = @{
  profile = '应用目录'; vscode = 'VS Code 扩展'; cursor = 'Cursor 扩展'; windsurf = 'Windsurf 扩展'
  trae = 'TRAE 扩展'; 'vscode-insiders' = 'VS Code Insiders 扩展'; ollama = 'Ollama 清单'
  lmstudio = 'LM Studio 模型文件'; huggingface = 'Hugging Face 缓存'
  modelscope = '魔搭 ModelScope 缓存'; settings = '默认模型配置'
}
$modelKinds = @{
  text = '文本'; code = '代码'; reasoning = '推理'; embedding = '向量嵌入'; rerank = '重排序'
  vision = '视觉'; audio = '音频'; image = '图像'; video = '视频'; multimodal = '多模态'; unknown = '类型未知'
}
$coverage = @{ complete = '检查完成'; partial = '仅检查到一部分'; unavailable = '未能检查' }

function Format-DiscoveryBrand([string]$Name) {
  if ($toolLabels.ContainsKey($Name)) { return $toolLabels[$Name] }
  return '未知应用'
}

function Format-DiscoveryAssets($Assets) {
  if (-not $Assets) { return '最近一次成功报送未包含扩展盘点。' }
  $lines = @(
    '应用和扩展 ' + $Assets.agents.Count + ' 项 · 模型线索 ' + $Assets.models.Count + ' 项'
    '目录与配置只能说明存在相关线索，无法确认实际使用。'
    foreach ($scan in $Assets.scans) {
      ''
      $assetSources[$scan.source] + ' · ' + $coverage[$scan.status]
      foreach ($agent in $Assets.agents) {
        if ($agent.source -ceq $scan.source) { '• ' + (Format-DiscoveryBrand $agent.id) }
      }
      foreach ($model in $Assets.models) {
        if ($model.source -ceq $scan.source) {
          $parts = @(
            if ($model.agent) { $settingsAgentLabels[$model.agent] }
            if ($model.family) { $familyLabels[$model.family] }
            if ($model.provider) { '服务商 ' + $providerLabels[$model.provider] }
            $modelKinds[$model.kind]
            $model.format
          )
          '• ' + ($parts -join ' · ')
          '    ' + $model.ref
        }
      }
    }
  )
  return $lines -join [Environment]::NewLine
}

function Update-DiscoverySchedule {
  if (-not $profile) {
    $schedule.Text = '请联系单位 IT 支持开通本机采集。'
    $schedCardValue.Text = '待开通'
    $schedCardSub.Text = '联系单位 IT 支持'
    return
  }
  try {
    $task = Get-ScheduledTask -TaskName (Get-ScarletDiscoveryTaskName) -TaskPath '\' -ErrorAction Stop
    switch ($task.State) {
      'Disabled' {
        $schedule.Text = '自动采集未开启'
        $schedCardValue.Text = '未开启'
        $schedCardSub.Text = '仅手动检查报送'
      }
      'Unknown' {
        $schedule.Text = '暂时无法确认自动采集状态'
        $schedCardValue.Text = '待确认'
        $schedCardSub.Text = '任务状态未知'
      }
      default {
        $schedule.Text = '自动采集已开启 · 登录时及每 30 分钟'
        $schedCardValue.Text = '每 30 分钟'
        $schedCardSub.Text = '登录自动巡检已开启'
      }
    }
  } catch {
    $schedule.Text = if ($_.CategoryInfo.Category -eq 'ObjectNotFound') { '自动采集未开启' } else { '暂时无法确认自动采集状态' }
    $schedCardValue.Text = if ($_.CategoryInfo.Category -eq 'ObjectNotFound') { '未开启' } else { '待确认' }
    $schedCardSub.Text = '仅手动检查报送'
  }
  try {
    $scopeName = switch (Get-ScarletDiscoveryScope $root $profile.sourceId) {
      'assets' { '含应用、扩展、更多 Skills 与模型' }
      'model-settings' { '含扩展盘点和默认模型配置' }
      default { '基础检查' }
    }
    $schedule.Text += ' · ' + $scopeName
  } catch { $schedule.Text += ' · 无法确认采集范围' }
}

function Update-DiscoveryStatus {
  $record = $null
  $available = $true
  if ($profile) {
    try { $record = Get-ScarletDiscoveryStatus $root $profile.sourceId } catch { $available = $false }
  }
  if (-not $profile) {
    Set-DiscoveryStatus '本机尚未开通采集'
  } elseif (-not $available) {
    Set-DiscoveryStatus '暂时无法查看记录' 'warn'
  } elseif (-not $record) {
    Set-DiscoveryStatus '等待首次报送'
  } else {
    switch ($record.result) {
      accepted { Set-DiscoveryStatus '上次报送成功' 'good' }
      'timed-out' { Set-DiscoveryStatus '上次报送超时' 'warn' }
      default { Set-DiscoveryStatus '上次报送未成功' 'warn' }
    }
  }
  $attempt.Text = if ($record) { '最近一次尝试 · ' + $record.completedAt.ToLocalTime().ToString('yyyy-MM-dd HH:mm:ss') } else { '' }
  $lastSuccess.Text = if ($record -and $record.lastSuccessfulAt) { $record.lastSuccessfulAt.ToLocalTime().ToString('yyyy-MM-dd HH:mm:ss') } else { '本机暂无成功报送记录' }

  if (-not $record -or -not $record.summary) {
    $toolsCardValue.Text = '—'
    $toolsCardSub.Text = '等待首次报送'
    $skillsCardValue.Text = '—'
    $skillsCardSub.Text = '等待首次报送'
    $toolChoice.Text = 'AI 工具(&T)'
    $skillChoice.Text = 'Skills (&S)'
    $text = if ($record -and $record.lastSuccessfulAt) { '这次报送没有可查看的本机明细。下一次成功报送后会更新这里。' } else { '成功报送后可在此查看具体项目。' }
    $script:toolText = $text
    $script:skillText = $text
    $script:assetText = $text
    Update-DiscoveryDetail
    return
  }

  $summary = $record.summary
  $toolsCardValue.Text = [string]$summary.tools.Count
  $toolsCardSub.Text = '进程扫描 · ' + $coverage[$summary.processScan]
  $skillsCardValue.Text = [string]$summary.skills.Count
  $runtimeCount = @($summary.skills | ForEach-Object { $_.runtime } | Select-Object -Unique).Count
  $skillsCardSub.Text = if ($runtimeCount -gt 0) { '覆盖 ' + $runtimeCount + ' 个运行环境' } else { '暂无本地 Skill' }
  $toolChoice.Text = 'AI 工具 (' + $summary.tools.Count + ')'
  $skillChoice.Text = 'Skills (' + $summary.skills.Count + ')'

  $toolLines = @(
    '检查覆盖 · ' + $coverage[$summary.processScan]
    ''
    if ($summary.tools.Count) { foreach ($tool in $summary.tools) { '• ' + (Format-DiscoveryBrand $tool) } }
    elseif ($summary.processScan -eq 'complete') { '本次未发现受支持的 AI 工具在运行。' }
    else { '本次没有报送工具名称，检查覆盖不完整。' }
  )
  $skillLines = @(
    if ($summary.skills.Count) {
      foreach ($skill in $summary.skills) { '• ' + $skill.name + '  ·  ' + $runtimeLabels[$skill.runtime] }
    } elseif ($summary.skillScans.Count -and @($summary.skillScans | Where-Object { $_.status -ne 'complete' }).Count -eq 0) {
      '本次未发现受支持的 Skills。'
    } else { '本次没有报送 Skills 名称，检查覆盖不完整。' }
    if ($summary.skillScans.Count) {
      ''
      '检查覆盖'
      foreach ($scan in $summary.skillScans) { $runtimeLabels[$scan.runtime] + ' · ' + $coverage[$scan.status] }
    }
  )
  $script:toolText = $toolLines -join [Environment]::NewLine
  $script:skillText = $skillLines -join [Environment]::NewLine
  $script:assetText = Format-DiscoveryAssets $summary.assets
  Update-DiscoveryDetail
}

$script:collectionProcess = $null
$script:nextRefresh = [DateTime]::MinValue
$script:nextScheduleRefresh = [DateTime]::UtcNow.AddSeconds(30)
$timer = [Windows.Forms.Timer]::new()
$timer.Interval = 500
$timer.Add_Tick({
  if ([DateTime]::UtcNow -ge $script:nextScheduleRefresh) {
    Update-DiscoverySchedule
    $script:nextScheduleRefresh = [DateTime]::UtcNow.AddSeconds(30)
  }
  if (-not $script:collectionProcess) {
    if ([DateTime]::UtcNow -ge $script:nextRefresh) {
      Update-DiscoveryStatus
      $script:nextRefresh = [DateTime]::UtcNow.AddSeconds(5)
    }
    return
  }
  if (-not $script:collectionProcess.HasExited) { return }
  $exitCode = $script:collectionProcess.ExitCode
  $script:collectionProcess.Dispose()
  $script:collectionProcess = $null
  $collect.Enabled = $true
  Update-DiscoveryStatus
  if ($exitCode -eq 2) {
    Set-DiscoveryStatus '已有一次检查正在进行'
    $script:nextRefresh = [DateTime]::UtcNow.AddSeconds(2)
  } elseif ($exitCode -ne 0) {
    Set-DiscoveryStatus '本次报送未成功 · 可以重试' 'warn'
    $script:nextRefresh = [DateTime]::UtcNow.AddSeconds(12)
  }
})
$collect.Add_Click({
  try {
    $worker = Join-Path $root 'Invoke-ScarletDiscovery.ps1'
    Assert-ScarletDiscoveryPrivate $worker
    $exe = Join-Path $PSHOME 'powershell.exe'
    $arguments = '-NoProfile -NonInteractive -WindowStyle Hidden -File "' + $worker + '"'
    $script:collectionProcess = Start-Process -FilePath $exe -ArgumentList $arguments -WindowStyle Hidden -PassThru
    $collect.Enabled = $false
    Set-DiscoveryStatus '正在检查并报送…' 'teal'
  } catch {
    Set-DiscoveryStatus '无法开始检查 · 请联系单位 IT 支持' 'warn'
    $script:nextRefresh = [DateTime]::UtcNow.AddSeconds(12)
  }
})
try {
  Update-DiscoverySchedule
  Update-DiscoveryStatus
  if ($profile) { $timer.Start() }
  [void]$form.ShowDialog()
} finally {
  if ($script:collectionProcess) { $script:collectionProcess.Dispose() }
  $timer.Dispose()
  $form.Dispose()
}
