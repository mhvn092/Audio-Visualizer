param(
    [string]$Audio = "",
    [switch]$LiveUE5Viewport
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$UEExe = "D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8\Engine\Binaries\Win64\UnrealEditor.exe"
$Proj = Join-Path $Root "spikes\spike-a-ue5-mrq\SpikeA.uproject"
$StageLinkScript = Join-Path $Root "studio_ue\live_stagelink.py"

if ($LiveUE5Viewport) {
    if (-not (Test-Path $UEExe)) {
        Write-Error "UnrealEditor.exe not found at $UEExe"
    }
    Start-Process -FilePath $UEExe -ArgumentList "`"$Proj`" `"-ExecutePythonScript=__import__('live_stagelink').start_live_stagelink()`" -ResX=1920 -ResY=1080"
}

$argsList = @("-tier=Ultra", "-width=1920", "-height=1080", "-stagelink=127.0.0.1:9750")
if ($Audio -ne "") {
    $argsList += "-replay=`"$Audio`""
}

Push-Location $Root
try {
    & (Join-Path $Root "visualizer.exe") @argsList
} finally {
    Pop-Location
}
