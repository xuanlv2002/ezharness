param([Parameter(Mandatory=$true)][long]$Hwnd, [int]$Max = 200, [string]$Role = "", [string]$Name = "")
$ErrorActionPreference = "Stop"
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$AE = [System.Windows.Automation.AutomationElement]
$root = $AE::FromHandle([IntPtr]$Hwnd)
if ($root -eq $null) { Write-Output "[]"; exit 0 }
$all = $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
$out = @()
$n = 0
foreach ($e in $all) {
  if ($n -ge $Max) { break }
  try {
    $ct = $e.Current
    $nm = $ct.Name
    $role = $ct.ControlType.ProgrammaticName -replace '^ControlType\.', ''
    if ($Role -ne "" -and $role.ToLower() -ne $Role.ToLower()) { continue }
    if ($Name -ne "" -and ($nm -eq $null -or $nm.IndexOf($Name, [System.StringComparison]::OrdinalIgnoreCase) -lt 0)) { continue }
    $r = $ct.BoundingRectangle
    if ($r.IsEmpty -or $r.Width -le 0 -or $r.Height -le 0) { continue }
    $out += [pscustomobject]@{
      role = $role; name = $nm; aid = $ct.AutomationId;
      x = [int]$r.X; y = [int]$r.Y; w = [int]$r.Width; h = [int]$r.Height;
      enabled = [bool]$ct.IsEnabled; focusable = [bool]$ct.IsKeyboardFocusable; offscreen = [bool]$ct.IsOffscreen
    }
    $n++
  } catch {}
}
if ($out.Count -eq 0) { Write-Output "[]" } else { ConvertTo-Json -InputObject @($out) -Compress -Depth 3 }
