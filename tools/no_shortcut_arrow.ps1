# 去掉桌面/开始菜单快捷方式左下角那个小箭头（当前用户有效，可还原）
#
#   powershell -ExecutionPolicy Bypass -File tools\no_shortcut_arrow.ps1           # 去掉箭头
#   powershell -ExecutionPolicy Bypass -File tools\no_shortcut_arrow.ps1 -Restore  # 还原
#
# 原理：Shell Icons 的 29 号图标就是快捷方式叠加箭头，把它指向一张全透明的 ico，
# 箭头就没了。这是全用户级设置，桌面、开始菜单、任务栏的快捷方式一起变；
# 每次改完要重启 explorer 才生效（会闪一下任务栏，开着的程序不受影响）。
param([switch]$Restore)

$ErrorActionPreference = "Stop"
$key = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\Shell Icons"
$dir = Join-Path $env:LOCALAPPDATA "YunRemote"
$blank = Join-Path $dir "blank.ico"
$bak = Join-Path $dir "shellicons-29.txt"

function Restart-Explorer {
    Stop-Process -Name explorer -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 800
    if (-not (Get-Process explorer -ErrorAction SilentlyContinue)) { Start-Process explorer.exe }
    Start-Sleep -Milliseconds 1200
}

if (-not (Test-Path $dir)) { New-Item -ItemType Directory -Path $dir | Out-Null }

if ($Restore) {
    if (Test-Path $bak) {
        $old = (Get-Content $bak -Raw).Trim()
        if ($old) { New-ItemProperty -Path $key -Name "29" -Value $old -PropertyType String -Force | Out-Null }
        else { Remove-ItemProperty -Path $key -Name "29" -ErrorAction SilentlyContinue }
        Remove-Item $bak -Force
        Write-Host "已还原快捷方式箭头"
    } else {
        Write-Host "没有备份，未做修改"
    }
    Restart-Explorer
    return
}

# 备份原值（空字符串表示原本就没有这个键）
if (-not (Test-Path $bak)) {
    $cur = ""
    if (Test-Path $key) {
        $p = Get-ItemProperty -Path $key -Name "29" -ErrorAction SilentlyContinue
        if ($p) { $cur = [string]$p."29" }
    }
    Set-Content -Path $bak -Value $cur -NoNewline -Encoding utf8
    Write-Host "原值已备份到 $bak"
}

# 生成一张 256×256 全透明的 ico
if (-not (Test-Path $blank)) {
    Add-Type -AssemblyName System.Drawing
    $bmp = New-Object System.Drawing.Bitmap 256, 256
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.Clear([System.Drawing.Color]::Transparent)
    $ico = [System.Drawing.Icon]::FromHandle($bmp.GetHicon())
    $fs = [System.IO.File]::Create($blank)
    $ico.Save($fs)
    $fs.Close()
    $g.Dispose(); $bmp.Dispose()
}

if (-not (Test-Path $key)) { New-Item -Path $key -Force | Out-Null }
New-ItemProperty -Path $key -Name "29" -Value $blank -PropertyType String -Force | Out-Null
Write-Host "已指向透明图标：$blank"
Restart-Explorer
Write-Host "完成。标题栏/桌面会闪一下是正常的。"
