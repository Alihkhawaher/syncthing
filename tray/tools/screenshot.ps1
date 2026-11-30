# Captures the Syncthing Tray window (title "Syncthing") to a PNG, for the README screenshots.
# Uses PrintWindow with PW_RENDERFULLCONTENT so the GPU-drawn content is included even if another
# window covers it.
#   pwsh -File tools\screenshot.ps1 -Out docs\screenshots\overview.png
param(
    [Parameter(Mandatory)] [string] $Out,
    [string] $Title = 'Syncthing',
    # Gio names the window class after the executable; a demo copy run as sttray-demo.exe
    # is told apart from the real tray's window this way.
    [string] $Class = 'sttray.exe'
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class WinCap {
    [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindow(string cls, string title);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr hdc, uint flags);
    [DllImport("dwmapi.dll")] public static extern int DwmGetWindowAttribute(IntPtr h, int attr, out RECT r, int size);
    [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr ctx);
}
'@
# Per-monitor DPI aware, so every rectangle is in physical pixels (scaled displays).
[void][WinCap]::SetProcessDpiAwarenessContext([IntPtr]::new(-4))
$h = [WinCap]::FindWindow($Class, $Title)
if ($h -eq [IntPtr]::Zero) { throw "window '$Title' not found" }
$r = New-Object WinCap+RECT
[void][WinCap]::GetWindowRect($h, [ref]$r)
$w = $r.R - $r.L; $hgt = $r.B - $r.T
$bmp = New-Object System.Drawing.Bitmap $w, $hgt
$g = [System.Drawing.Graphics]::FromImage($bmp)
$hdc = $g.GetHdc()
[void][WinCap]::PrintWindow($h, $hdc, 2)   # PW_RENDERFULLCONTENT
$g.ReleaseHdc($hdc)
# Crop the invisible resize border to the visible frame.
$f = New-Object WinCap+RECT
if ([WinCap]::DwmGetWindowAttribute($h, 9, [ref]$f, 16) -eq 0) {   # DWMWA_EXTENDED_FRAME_BOUNDS
    $crop = New-Object System.Drawing.Rectangle ($f.L - $r.L), ($f.T - $r.T), ($f.R - $f.L), ($f.B - $f.T)
    $bmp = $bmp.Clone($crop, $bmp.PixelFormat)
}
New-Item -ItemType Directory -Force (Split-Path $Out) | Out-Null
$bmp.Save($Out, [System.Drawing.Imaging.ImageFormat]::Png)
"saved $Out ($($bmp.Width)x$($bmp.Height))"
