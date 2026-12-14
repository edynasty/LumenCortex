param(
    [Parameter(Mandatory = $true)][string]$CandidateDir,
    [Parameter(Mandatory = $true)][string]$EvidenceDir,
    [Parameter(Mandatory = $true)][string]$TransportDir
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$EXPECTED_C2_COMMIT = 'f46065fa0d1b84a02976ece021445994704045e7'
$EXPECTED_C2_TREE   = '1800390131ab96f0d4a22cced8c5c547fe167d3d'
$EXPECTED_C1_COMMIT = '1cd44291acb9d66ff15bdbe2fe481cb87e0cc6f9'
$EXPECTED_C1_TREE   = '5883463c4fd562b4f1367e6c3a0843daba75e41f'
$EXPECTED_GO_PREFIX = 'go version go1.27.4 '
$CONTROLLED_SPEC_SHA256 = '4a25323b8c69d1fedeb4b21f77cbfcb79ad772c4c3f4defc88680f479ab668e7'

$Utf8NoBom = [System.Text.UTF8Encoding]::new($false)

function Get-UtcNow {
    return [DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ss.ffffff+00:00')
}

function Write-Utf8File {
    param([string]$Path, [string]$Text)
    $parent = Split-Path -Parent $Path
    if ($parent -and -not (Test-Path -LiteralPath $parent)) {
        New-Item -ItemType Directory -Force -Path $parent | Out-Null
    }
    [System.IO.File]::WriteAllText($Path, $Text, $Utf8NoBom)
}

function Write-JsonFile {
    param([string]$Path, [object]$Data)
    $json = ($Data | ConvertTo-Json -Depth 12) + "`n"
    Write-Utf8File -Path $Path -Text $json
}

function Invoke-NativeProcess {
    param(
        [string]$FileName,
        [string[]]$Arguments = @(),
        [string]$WorkingDirectory = '',
        [hashtable]$EnvOverride = $null,
        [int]$TimeoutMs = 300000
    )
    $started = Get-UtcNow
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $psi = [System.Diagnostics.ProcessStartInfo]::new()
    $psi.FileName = $FileName
    foreach ($a in $Arguments) {
        [void]$psi.ArgumentList.Add($a)
    }
    if ($WorkingDirectory) {
        $psi.WorkingDirectory = $WorkingDirectory
    }
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.StandardOutputEncoding = [System.Text.UTF8Encoding]::new($false)
    $psi.StandardErrorEncoding = [System.Text.UTF8Encoding]::new($false)

    if ($null -ne $EnvOverride) {
        $psi.Environment.Clear()
        foreach ($k in $EnvOverride.Keys) {
            $psi.Environment[$k] = [string]$EnvOverride[$k]
        }
    }

    $proc = [System.Diagnostics.Process]::new()
    $proc.StartInfo = $psi
    [void]$proc.Start()
    $outTask = $proc.StandardOutput.ReadToEndAsync()
    $errTask = $proc.StandardError.ReadToEndAsync()
    $exited = $proc.WaitForExit($TimeoutMs)
    if (-not $exited) {
        try { $proc.Kill($true) } catch {}
        $proc.WaitForExit(5000) | Out-Null
        $code = -124
    } else {
        $code = $proc.ExitCode
    }
    $stdout = $outTask.GetAwaiter().GetResult()
    $stderr = $errTask.GetAwaiter().GetResult()
    $sw.Stop()
    $proc.Dispose()

    return [ordered]@{
        argv         = @($FileName) + $Arguments
        exit_code    = $code
        stdout       = $stdout
        stderr       = $stderr
        started_utc  = $started
        ended_utc    = Get-UtcNow
        duration_sec = [Math]::Round($sw.Elapsed.TotalSeconds, 3)
    }
}

function Get-GitIdentity {
    param([string]$RepoDir)
    $rev = Invoke-NativeProcess -FileName 'git' -Arguments @('rev-parse', 'HEAD', 'HEAD^{tree}', 'HEAD^', 'HEAD^^{tree}') -WorkingDirectory $RepoDir
    $lines = @()
    if ($rev.exit_code -eq 0 -and $rev.stdout) {
        $lines = @($rev.stdout -split "`r?`n" | Where-Object { $_ -ne '' })
    }
    $st = Invoke-NativeProcess -FileName 'git' -Arguments @('status', '--porcelain') -WorkingDirectory $RepoDir
    $head = if ($lines.Count -gt 0) { $lines[0].Trim() } else { '' }
    $headTree = if ($lines.Count -gt 1) { $lines[1].Trim() } else { '' }
    $parent = if ($lines.Count -gt 2) { $lines[2].Trim() } else { '' }
    $parentTree = if ($lines.Count -gt 3) { $lines[3].Trim() } else { '' }
    $clean = ($st.exit_code -eq 0 -and $st.stdout -eq '')

    return [ordered]@{
        repo_dir                    = $RepoDir
        captured_utc                = Get-UtcNow
        rev_parse_exit              = $rev.exit_code
        head                        = $head
        head_tree                   = $headTree
        parent                      = $parent
        parent_tree                 = $parentTree
        status_exit                 = $st.exit_code
        status_porcelain            = $st.stdout
        working_tree_clean          = $clean
        matches_frozen_v9_c2_and_c1 = (
            ($head -ceq $EXPECTED_C2_COMMIT) -and
            ($headTree -ceq $EXPECTED_C2_TREE) -and
            ($parent -ceq $EXPECTED_C1_COMMIT) -and
            ($parentTree -ceq $EXPECTED_C1_TREE) -and
            $clean
        )
    }
}

function New-CleanTestEnv {
    param(
        [string]$GoProxy,
        [string]$GoModCache,
        [string]$GoCache
    )
    $blockedPrefixes = @('GITHUB_', 'ACTIONS_', 'INPUT_', 'LC_', 'LCX_', 'MP_', 'RUNNER_TRACKING_')
    $blockedSubstrings = @('TOKEN', 'SECRET', 'API_KEY', 'PASSWORD', 'CREDENTIAL', 'AUTH')
    $envMap = @{}
    foreach ($entry in [System.Environment]::GetEnvironmentVariables().GetEnumerator()) {
        $k = [string]$entry.Key
        $ku = $k.ToUpperInvariant()
        $skip = $false
        foreach ($p in $blockedPrefixes) {
            if ($ku.StartsWith($p)) { $skip = $true; break }
        }
        if (-not $skip) {
            foreach ($s in $blockedSubstrings) {
                if ($ku.Contains($s)) { $skip = $true; break }
            }
        }
        if (-not $skip) {
            $envMap[$k] = [string]$entry.Value
        }
    }
    $envMap['CGO_ENABLED'] = '1'
    $envMap['GOTOOLCHAIN'] = 'local'
    $envMap['GOPROXY']     = $GoProxy
    $envMap['GOMODCACHE']  = $GoModCache
    $envMap['GOCACHE']     = $GoCache
    return $envMap
}

function Get-ProcessSnapshotText {
    $rows = Get-Process | Sort-Object Id | ForEach-Object {
        $st = ''
        try { $st = $_.StartTime.ToUniversalTime().ToString('o') } catch { $st = 'n/a' }
        '{0,8}  {1,-32}  {2}' -f $_.Id, $_.ProcessName, $st
    }
    return ("     PID  ProcessName                       StartTimeUTC`n" + ($rows -join "`n") + "`n")
}

$startedUtc = Get-UtcNow
$CandidatePath = (Resolve-Path -LiteralPath $CandidateDir).Path
$TransportPath = (Resolve-Path -LiteralPath $TransportDir).Path
New-Item -ItemType Directory -Force -Path $EvidenceDir | Out-Null
$EvidencePath = (Resolve-Path -LiteralPath $EvidenceDir).Path
$CapDir = Join-Path $EvidencePath 'raw\capability'
New-Item -ItemType Directory -Force -Path $CapDir | Out-Null

# 1. Step 0 identity before anything runs
$candBefore = Get-GitIdentity -RepoDir $CandidatePath
Write-JsonFile -Path (Join-Path $EvidencePath 'candidate_before.json') -Data $candBefore

$trRev = Invoke-NativeProcess -FileName 'git' -Arguments @('rev-parse', 'HEAD', 'HEAD^{tree}', 'HEAD^', 'HEAD^^{tree}') -WorkingDirectory $TransportPath
$trLines = @($trRev.stdout -split "`r?`n" | Where-Object { $_ -ne '' })
$trDiffNames = Invoke-NativeProcess -FileName 'git' -Arguments @('diff', '--name-only', 'HEAD^', 'HEAD') -WorkingDirectory $TransportPath
$trNonGhDiff = Invoke-NativeProcess -FileName 'git' -Arguments @('diff', '--exit-code', $EXPECTED_C1_COMMIT, 'HEAD', '--', '.', ':(exclude,top).github/') -WorkingDirectory $TransportPath
$scriptHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $PSCommandPath).Hash.ToLowerInvariant()

$transportIdentity = [ordered]@{
    head                         = if ($trLines.Count -gt 0) { $trLines[0].Trim() } else { '' }
    head_tree                    = if ($trLines.Count -gt 1) { $trLines[1].Trim() } else { '' }
    parent                       = if ($trLines.Count -gt 2) { $trLines[2].Trim() } else { '' }
    parent_tree                  = if ($trLines.Count -gt 3) { $trLines[3].Trim() } else { '' }
    changed_files_from_c2        = @($trDiffNames.stdout -split "`r?`n" | Where-Object { $_ -ne '' })
    non_github_diff_vs_c1_empty  = ($trNonGhDiff.exit_code -eq 0)
    github_sha                   = [string]$env:GITHUB_SHA
    github_workflow_sha          = [string]$env:GITHUB_WORKFLOW_SHA
    github_workflow_ref          = [string]$env:GITHUB_WORKFLOW_REF
    github_ref                   = [string]$env:GITHUB_REF
    github_repository            = [string]$env:GITHUB_REPOSITORY
    github_repository_id         = [string]$env:GITHUB_REPOSITORY_ID
    github_run_id                = [string]$env:GITHUB_RUN_ID
    github_run_attempt           = [string]$env:GITHUB_RUN_ATTEMPT
    github_job                   = [string]$env:GITHUB_JOB
    script_sha256                = $scriptHash
}
Write-JsonFile -Path (Join-Path $EvidencePath 'transport_identity.json') -Data $transportIdentity

# 2. Windows OS, build, image, identity, and native Go/CGO/GCC toolchain capture
$osVersionString = [System.Environment]::OSVersion.VersionString
$osCim = Get-CimInstance -ClassName Win32_OperatingSystem
$whoamiPlain = Invoke-NativeProcess -FileName 'whoami'
$whoamiUser  = Invoke-NativeProcess -FileName 'whoami' -Arguments @('/user')
$whoamiGroups = Invoke-NativeProcess -FileName 'whoami' -Arguments @('/groups')
$whoamiPriv  = Invoke-NativeProcess -FileName 'whoami' -Arguments @('/priv')

Write-Utf8File -Path (Join-Path $CapDir 'whoami.txt') -Text (
    "=== whoami ===`n$($whoamiPlain.stdout)`n" +
    "=== whoami /user ===`n$($whoamiUser.stdout)`n" +
    "=== whoami /groups ===`n$($whoamiGroups.stdout)`n" +
    "=== whoami /priv ===`n$($whoamiPriv.stdout)`n"
)

$goVer = Invoke-NativeProcess -FileName 'go' -Arguments @('version') -WorkingDirectory $CandidatePath
$goEnv = Invoke-NativeProcess -FileName 'go' -Arguments @('env', 'GOHOSTOS', 'GOHOSTARCH', 'GOOS', 'GOARCH', 'CGO_ENABLED', 'CC') -WorkingDirectory $CandidatePath
$gccCmd = Get-Command gcc -ErrorAction SilentlyContinue
$gccPath = if ($gccCmd) { $gccCmd.Source } else { '' }
$gccVer = if ($gccPath) { Invoke-NativeProcess -FileName $gccPath -Arguments @('--version') } else { [ordered]@{ exit_code = -1; stdout = ''; stderr = 'gcc not found' } }
$gccFirstLine = if ($gccVer.stdout) { (@($gccVer.stdout -split "`r?`n")[0]).Trim() } else { '' }

$hostAndToolchain = [ordered]@{
    captured_utc              = Get-UtcNow
    runner_name               = [string]$env:RUNNER_NAME
    runner_os                 = [string]$env:RUNNER_OS
    runner_arch               = [string]$env:RUNNER_ARCH
    image_os                  = [string]$env:ImageOS
    image_version             = [string]$env:ImageVersion
    computer_name             = [string]$env:COMPUTERNAME
    os_version_string         = $osVersionString
    win32_os_caption          = [string]$osCim.Caption
    win32_os_version          = [string]$osCim.Version
    win32_os_build_number     = [string]$osCim.BuildNumber
    win32_os_architecture     = [string]$osCim.OSArchitecture
    powershell_version        = $PSVersionTable.PSVersion.ToString()
    whoami                    = $whoamiPlain.stdout.Trim()
    whoami_user_raw           = $whoamiUser.stdout.Trim()
    go_version                = $goVer.stdout.Trim()
    go_env                    = @($goEnv.stdout -split "`r?`n" | Where-Object { $_ -ne '' })
    gcc_path                  = $gccPath
    gcc_version_first_line    = $gccFirstLine
    controlled_spec_sha256    = $CONTROLLED_SPEC_SHA256
}
Write-JsonFile -Path (Join-Path $EvidencePath 'host_and_toolchain.json') -Data $hostAndToolchain

# 3. Warm Go module cache online BEFORE running offline test
$runnerTemp = if ($env:RUNNER_TEMP) { $env:RUNNER_TEMP } else { [System.IO.Path]::GetTempPath() }
$goModCache = Join-Path $runnerTemp 'v9-l2-win-gomodcache'
$goCache    = Join-Path $runnerTemp 'v9-l2-win-gocache'
New-Item -ItemType Directory -Force -Path $goModCache | Out-Null
New-Item -ItemType Directory -Force -Path $goCache | Out-Null

$defaultProxy = if ($env:GOPROXY) { $env:GOPROXY } else { 'https://proxy.golang.org,direct' }
$onlineEnv = New-CleanTestEnv -GoProxy $defaultProxy -GoModCache $goModCache -GoCache $goCache
$modDl  = Invoke-NativeProcess -FileName 'go' -Arguments @('mod', 'download') -WorkingDirectory $CandidatePath -EnvOverride $onlineEnv -TimeoutMs 300000
$modVer = Invoke-NativeProcess -FileName 'go' -Arguments @('mod', 'verify')   -WorkingDirectory $CandidatePath -EnvOverride $onlineEnv -TimeoutMs 120000
Write-JsonFile -Path (Join-Path $EvidencePath 'mod_download_verify.json') -Data ([ordered]@{
    download = $modDl
    verify   = $modVer
})

# Precondition checks
$preconditionErrors = [System.Collections.Generic.List[string]]::new()
if (-not $candBefore.matches_frozen_v9_c2_and_c1) {
    $preconditionErrors.Add('candidate identity mismatch before test run')
}
if (-not $transportIdentity.non_github_diff_vs_c1_empty) {
    $preconditionErrors.Add('transport has non-.github diff vs C1')
}
if (-not $hostAndToolchain.go_version.StartsWith($EXPECTED_GO_PREFIX)) {
    $preconditionErrors.Add("unexpected Go version: $($hostAndToolchain.go_version)")
}
if ($modDl.exit_code -ne 0 -or $modVer.exit_code -ne 0) {
    $preconditionErrors.Add("go mod download/verify failed: dl=$($modDl.exit_code) ver=$($modVer.exit_code)")
}

# 4. Run TestWindowsManagedProcessTree (held #1283) offline with CGO_ENABLED=1
$batchDir = Join-Path $EvidencePath 'normal\windows-job-objects-shell-normal'
New-Item -ItemType Directory -Force -Path $batchDir | Out-Null

$offlineEnv = New-CleanTestEnv -GoProxy 'off' -GoModCache $goModCache -GoCache $goCache
$requiredTests = @(
    'TestWindowsManagedProcessTree',
    'TestWindowsManagedProcessTree/kill',
    'TestWindowsManagedProcessTree/timeout',
    'TestWindowsManagedProcessTree/owner_crash'
)
$testArgs = @('test', '-p=1', '-count=1', '-timeout=5m', '-json', '-v', '-run', '^TestWindowsManagedProcessTree$', './internal/shell')

$batchBefore = Get-GitIdentity -RepoDir $CandidatePath
Write-JsonFile -Path (Join-Path $batchDir 'before.json') -Data $batchBefore
Write-Utf8File -Path (Join-Path $batchDir 'ps-before.txt') -Text (Get-ProcessSnapshotText)
Write-JsonFile -Path (Join-Path $batchDir 'argv.json') -Data ([ordered]@{
    batch_id       = 'normal/windows-job-objects-shell-normal'
    mode           = 'normal'
    package        = './internal/shell'
    held_index     = 1283
    obligation_id  = 'L2-WINDOWS-1283'
    expected_tests = $requiredTests
    argv           = @('go') + $testArgs
    env_overrides  = [ordered]@{
        CGO_ENABLED = '1'
        GOPROXY     = 'off'
        GOTOOLCHAIN = 'local'
    }
})

$batchOk = $false
$testRes = $null
$parsed = [ordered]@{
    expected_tests       = $requiredTests
    pass_counts          = [ordered]@{}
    fail_counts          = [ordered]@{}
    skip_counts          = [ordered]@{}
    unexpected_tests     = @()
    skipped_events       = @()
    failed_events        = @()
    pkg_actions          = @()
    json_parse_errors    = @()
}
foreach ($t in $requiredTests) {
    $parsed.pass_counts[$t] = 0
    $parsed.fail_counts[$t] = 0
    $parsed.skip_counts[$t] = 0
}

if ($preconditionErrors.Count -eq 0) {
    $testRes = Invoke-NativeProcess -FileName 'go' -Arguments $testArgs -WorkingDirectory $CandidatePath -EnvOverride $offlineEnv -TimeoutMs 360000
    Write-Utf8File -Path (Join-Path $batchDir 'stdout.jsonl') -Text $testRes.stdout
    Write-Utf8File -Path (Join-Path $batchDir 'stderr.log') -Text $testRes.stderr
    Write-JsonFile -Path (Join-Path $batchDir 'exit.json') -Data ([ordered]@{
        batch_id     = 'normal/windows-job-objects-shell-normal'
        mode         = 'normal'
        exit_code    = $testRes.exit_code
        started_utc  = $testRes.started_utc
        ended_utc    = $testRes.ended_utc
        duration_sec = $testRes.duration_sec
        stdout_bytes = $Utf8NoBom.GetByteCount($testRes.stdout)
        stderr_bytes = $Utf8NoBom.GetByteCount($testRes.stderr)
    })

    $passCounts = @{}
    $failCounts = @{}
    $skipCounts = @{}
    foreach ($t in $requiredTests) {
        $passCounts[$t] = 0
        $failCounts[$t] = 0
        $skipCounts[$t] = 0
    }
    $seenUnexpected = [System.Collections.Generic.List[string]]::new()
    $skippedEvents  = [System.Collections.Generic.List[object]]::new()
    $failedEvents   = [System.Collections.Generic.List[object]]::new()
    $pkgActions     = [System.Collections.Generic.List[object]]::new()
    $parseErrors    = [System.Collections.Generic.List[string]]::new()

    $lineNo = 0
    foreach ($rawLine in ($testRes.stdout -split "`r?`n")) {
        $lineNo++
        $trimmed = $rawLine.Trim()
        if ($trimmed -eq '') { continue }
        try {
            $ev = $trimmed | ConvertFrom-Json -ErrorAction Stop
        } catch {
            $parseErrors.Add("line ${lineNo}: $_")
            continue
        }
        $act = if ($ev.PSObject.Properties['Action']) { [string]$ev.Action } else { '' }
        $tname = if ($ev.PSObject.Properties['Test']) { [string]$ev.Test } else { '' }
        $pkg = if ($ev.PSObject.Properties['Package']) { [string]$ev.Package } else { '' }
        if ($act -ceq 'pass' -or $act -ceq 'fail' -or $act -ceq 'skip') {
            if ($tname -ne '') {
                if (-not ($requiredTests -contains $tname)) {
                    if (-not ($seenUnexpected -contains $tname)) {
                        $seenUnexpected.Add($tname)
                    }
                }
                if ($act -ceq 'pass') {
                    if ($passCounts.ContainsKey($tname)) { $passCounts[$tname]++ }
                } elseif ($act -ceq 'fail') {
                    if ($failCounts.ContainsKey($tname)) { $failCounts[$tname]++ }
                    $failedEvents.Add([ordered]@{ test = $tname; package = $pkg; action = $act })
                } elseif ($act -ceq 'skip') {
                    if ($skipCounts.ContainsKey($tname)) { $skipCounts[$tname]++ }
                    $skippedEvents.Add([ordered]@{ test = $tname; package = $pkg; action = $act })
                }
            } else {
                $pkgActions.Add([ordered]@{ package = $pkg; action = $act })
            }
        }
    }

    foreach ($t in $requiredTests) {
        $parsed.pass_counts[$t] = $passCounts[$t]
        $parsed.fail_counts[$t] = $failCounts[$t]
        $parsed.skip_counts[$t] = $skipCounts[$t]
    }
    $parsed.unexpected_tests  = @($seenUnexpected)
    $parsed.skipped_events    = @($skippedEvents)
    $parsed.failed_events     = @($failedEvents)
    $parsed.pkg_actions       = @($pkgActions)
    $parsed.json_parse_errors = @($parseErrors)
}

Write-JsonFile -Path (Join-Path $batchDir 'terminals.json') -Data $parsed
Write-Utf8File -Path (Join-Path $batchDir 'ps-after.txt') -Text (Get-ProcessSnapshotText)
$batchAfter = Get-GitIdentity -RepoDir $CandidatePath
Write-JsonFile -Path (Join-Path $batchDir 'after.json') -Data $batchAfter

$allRequiredPassed = ($null -ne $testRes) -and ($testRes.exit_code -eq 0)
foreach ($t in $requiredTests) {
    if ($parsed.pass_counts[$t] -ne 1 -or $parsed.fail_counts[$t] -ne 0 -or $parsed.skip_counts[$t] -ne 0) {
        $allRequiredPassed = $false
    }
}
$batchOk = (
    $preconditionErrors.Count -eq 0 -and
    $allRequiredPassed -and
    $batchBefore.matches_frozen_v9_c2_and_c1 -and
    $batchAfter.matches_frozen_v9_c2_and_c1 -and
    $parsed.unexpected_tests.Count -eq 0 -and
    $parsed.skipped_events.Count -eq 0 -and
    $parsed.failed_events.Count -eq 0 -and
    $parsed.json_parse_errors.Count -eq 0
)

# 5. Process leak check
$leakedProcs = @(Get-Process | Where-Object { $_.ProcessName -like '*shell.test*' })
$leakLines = if ($leakedProcs.Count -gt 0) {
    ($leakedProcs | ForEach-Object { "LEAK pid=$($_.Id) name=$($_.ProcessName)" }) -join "`n"
} else {
    '# NO LEAKED shell.test PROCESSES'
}
Write-Utf8File -Path (Join-Path $EvidencePath 'PROCESS_LEAK_CHECK.txt') -Text (
    "# captured_utc=$(Get-UtcNow)`n# leaked_count=$($leakedProcs.Count)`n$leakLines`n`n# FULL PROCESS SNAPSHOT`n$(Get-ProcessSnapshotText)"
)

# 6. Post-run candidate identity
$candAfter = Get-GitIdentity -RepoDir $CandidatePath
Write-JsonFile -Path (Join-Path $EvidencePath 'candidate_after.json') -Data $candAfter

# 7. Skip reconciliation
$skipTsv = [System.Collections.Generic.List[string]]::new()
$skipTsv.Add("batch_id`tmode`ttest_name`tpackage`tdisposition`treason")
if ($preconditionErrors.Count -gt 0) {
    $skipTsv.Add("normal/windows-job-objects-shell-normal`tnormal`tTestWindowsManagedProcessTree`t./internal/shell`tNOT_RUN_PRECONDITION_HOLD`t$($preconditionErrors -join '; ')")
} elseif ($parsed.skipped_events.Count -gt 0) {
    foreach ($sk in $parsed.skipped_events) {
        $skipTsv.Add("normal/windows-job-objects-shell-normal`tnormal`t$($sk.test)`t$($sk.package)`tUNEXPECTED_SKIP`tskip observed in raw JSONL")
    }
} else {
    $skipTsv.Add("normal/windows-job-objects-shell-normal`tnormal`tNONE`t./internal/shell`tZERO_SKIPS_VERIFIED`t0 skips across TestWindowsManagedProcessTree and subtests /kill, /timeout, /owner_crash")
}
Write-Utf8File -Path (Join-Path $EvidencePath 'SKIP_RECONCILIATION.tsv') -Text (($skipTsv -join "`n") + "`n")

# 8. Windows Job Objects capability & preserved conditional dispositions receipt
$capReceipt = [ordered]@{
    captured_utc                   = Get-UtcNow
    position                       = '04-windows-job-objects-l2'
    os_version_string              = $osVersionString
    win32_os_caption               = $hostAndToolchain.win32_os_caption
    win32_os_version               = $hostAndToolchain.win32_os_version
    win32_os_build_number          = $hostAndToolchain.win32_os_build_number
    win32_os_architecture          = $hostAndToolchain.win32_os_architecture
    runner_image_os                = $hostAndToolchain.image_os
    runner_image_version           = $hostAndToolchain.image_version
    execution_identity             = $hostAndToolchain.whoami
    go_version                     = $hostAndToolchain.go_version
    cgo_enabled                    = '1'
    native_c_compiler              = $hostAndToolchain.gcc_version_first_line
    native_c_compiler_path         = $hostAndToolchain.gcc_path
    obligation_id                  = 'L2-WINDOWS-1283'
    held_index                     = 1283
    test_file                      = 'internal/shell/process_tree_windows_test.go'
    test_name                      = 'TestWindowsManagedProcessTree'
    record_sha256                  = '2d44569eb0f5fe052504485497cfcd1bdbcaaacfdfc8af62b462914b58edc701'
    job_objects_mechanism          = 'Win32 CreateJobObject / JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE / AssignProcessToJobObject / TerminateJobObject'
    subtests_verified              = $parsed.pass_counts
    applicable_boundaries_and_preserved_dispositions = [ordered]@{
        windows_full_cgo_race = 'PROVISIONAL_TOOLCHAIN_GATED_NOT_RUN'
        windows_ipc           = 'NOT_APPLICABLE_NOT_PASS'
        windows_ipc_authority = 'HP-G18-PLATFORM-SCOPE (ErrWindowsIPCNotAuthorized)'
        non_substitution_note = 'Windows Normal, IPC exclusion, GCC version, and cross-compilation do not substitute for native Job Objects execution; full-module Windows CGO Race remains PROVISIONAL_TOOLCHAIN_GATED_NOT_RUN.'
    }
}
Write-JsonFile -Path (Join-Path $EvidencePath 'WINDOWS_JOB_OBJECTS_CAPABILITY_RECEIPT.json') -Data $capReceipt

$overallPass = (
    $batchOk -and
    $candAfter.matches_frozen_v9_c2_and_c1 -and
    ($leakedProcs.Count -eq 0)
)
$endedUtc = Get-UtcNow

$summary = [ordered]@{
    position                        = '04-windows-job-objects-l2'
    started_utc                     = $startedUtc
    ended_utc                       = $endedUtc
    overall_status                  = if ($overallPass) { 'EXECUTED_PASS_WINDOWS_JOB_OBJECTS_L2_1_OF_1_PLUS_3_SUBTESTS' } else { 'HOLD_OR_FAILURE_SEALED_ORIGINAL' }
    overall_pass                    = $overallPass
    precondition_errors             = @($preconditionErrors)
    candidate_before_ok             = $candBefore.matches_frozen_v9_c2_and_c1
    candidate_after_ok              = $candAfter.matches_frozen_v9_c2_and_c1
    exit_code                       = if ($null -ne $testRes) { $testRes.exit_code } else { -1 }
    duration_sec                    = if ($null -ne $testRes) { $testRes.duration_sec } else { 0 }
    required_tests_pass_counts      = $parsed.pass_counts
    skipped_events_count            = $parsed.skipped_events.Count
    failed_events_count             = $parsed.failed_events.Count
    leaked_process_count            = $leakedProcs.Count
    preserved_dispositions          = [ordered]@{
        windows_full_cgo_race = 'PROVISIONAL_TOOLCHAIN_GATED_NOT_RUN'
        windows_ipc           = 'NOT_APPLICABLE_NOT_PASS'
    }
}
Write-JsonFile -Path (Join-Path $EvidencePath 'EXECUTION_SUMMARY.json') -Data $summary

# 9. Seal SHA256SUMS using Get-FileHash -Algorithm SHA256 and verify EVERY entry item-by-item
$allFiles = Get-ChildItem -LiteralPath $EvidencePath -Recurse -File | ForEach-Object {
    $rel = [System.IO.Path]::GetRelativePath($EvidencePath, $_.FullName).Replace('\', '/')
    [PSCustomObject]@{
        FullName = $_.FullName
        RelPath  = $rel
    }
} | Where-Object {
    $_.RelPath -cne 'SHA256SUMS' -and $_.RelPath -cne 'GET_FILEHASH_VERIFICATION.json'
} | Sort-Object -Property RelPath

$manifestLines = [System.Collections.Generic.List[string]]::new()
foreach ($f in $allFiles) {
    $h = (Get-FileHash -Algorithm SHA256 -LiteralPath $f.FullName).Hash.ToLowerInvariant()
    $manifestLines.Add("$h  $($f.RelPath)")
}
$manifestPath = Join-Path $EvidencePath 'SHA256SUMS'
Write-Utf8File -Path $manifestPath -Text (($manifestLines -join "`n") + "`n")
$manifestSha256 = (Get-FileHash -Algorithm SHA256 -LiteralPath $manifestPath).Hash.ToLowerInvariant()

# Per-item independent re-verification via Get-FileHash -Algorithm SHA256 -LiteralPath
$verifyEntries = [System.Collections.Generic.List[object]]::new()
$verifiedCount = 0
$mismatchCount = 0
foreach ($line in ($manifestLines)) {
    $parts = $line -split '  ', 2
    $expectedHash = $parts[0]
    $relPath = $parts[1]
    $absPath = Join-Path $EvidencePath ($relPath.Replace('/', '\'))
    $actualHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $absPath).Hash.ToLowerInvariant()
    $match = ($actualHash -ceq $expectedHash)
    if ($match) { $verifiedCount++ } else { $mismatchCount++ }
    $verifyEntries.Add([ordered]@{
        path            = $relPath
        expected_sha256 = $expectedHash
        actual_sha256   = $actualHash
        match           = $match
    })
}

$verifyReport = [ordered]@{
    verified_utc          = Get-UtcNow
    method                = 'Get-FileHash -Algorithm SHA256 -LiteralPath <file>'
    manifest_file         = 'SHA256SUMS'
    manifest_sha256       = $manifestSha256
    total_entries         = $verifyEntries.Count
    verified_entries      = $verifiedCount
    mismatch_entries      = $mismatchCount
    all_ok                = ($mismatchCount -eq 0 -and $verifiedCount -eq $verifyEntries.Count)
    entries               = @($verifyEntries)
}
Write-JsonFile -Path (Join-Path $EvidencePath 'GET_FILEHASH_VERIFICATION.json') -Data $verifyReport

Write-Host ("[SEAL] entries={0} verified={1} mismatches={2} manifest_sha256={3} overall_pass={4}" -f $verifyReport.total_entries, $verifyReport.verified_entries, $verifyReport.mismatch_entries, $manifestSha256, $overallPass)

if (-not $verifyReport.all_ok) {
    Write-Error 'Get-FileHash per-item verification failed'
    exit 1
}
if (-not $overallPass) {
    exit 1
}
exit 0
