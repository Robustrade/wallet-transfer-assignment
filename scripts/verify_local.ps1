[CmdletBinding()]
param(
    [ValidateRange(1024, 65535)]
    [int]$HttpPort = 18080
)

$ErrorActionPreference = "Stop"
Add-Type -AssemblyName System.Net.Http -ErrorAction Stop
$repositoryRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$runId = [Guid]::NewGuid().ToString("N")
$temporaryRoot = Join-Path ([System.IO.Path]::GetTempPath()) "wallet-transfer-verify-$runId"
$serverExecutable = Join-Path $temporaryRoot "wallet-transfer-server.exe"
$serverStdout = Join-Path $temporaryRoot "server.stdout.log"
$serverStderr = Join-Path $temporaryRoot "server.stderr.log"
$coverageProfile = Join-Path $temporaryRoot "coverage.out"
$serverProcess = $null
$failure = $null
$locationPushed = $false
$passes = New-Object System.Collections.Generic.List[string]
$environmentNames = @(
    "DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "DB_SSLMODE",
    "DB_CONNECT_TIMEOUT", "TRANSFER_TIMEOUT", "HTTP_ADDR", "RUN_POSTGRES_INTEGRATION", "PGPASSWORD"
)
$originalEnvironment = @{}
foreach ($name in $environmentNames) {
    $originalEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, "Process")
}

function Invoke-CheckedCommand {
    param(
        [Parameter(Mandatory = $true)][string]$Label,
        [Parameter(Mandatory = $true)][string]$Executable,
        [Parameter(Mandatory = $true)][string[]]$Arguments
    )

    & $Executable @Arguments
    $exitCode = $LASTEXITCODE
    if ($exitCode -ne 0) {
        throw "$Label failed with exit code $exitCode."
    }
    $script:passes.Add($Label) | Out-Null
}

function Invoke-Psql {
    param([Parameter(Mandatory = $true)][string]$Query)

    $output = & psql -X -q -t -A -w `
        -h $env:DB_HOST -p $env:DB_PORT -U $env:DB_USER -d $env:DB_NAME `
        -v ON_ERROR_STOP=1 -c $Query
    $exitCode = $LASTEXITCODE
    if ($exitCode -ne 0) {
        throw "psql query failed with exit code $exitCode."
    }
    return (($output | Out-String).Trim())
}

function Invoke-TransferHttpPost {
    param(
        [Parameter(Mandatory = $true)][string]$Uri,
        [Parameter(Mandatory = $true)][string]$Body
    )

    $httpClient = [System.Net.Http.HttpClient]::new()
    $httpClient.Timeout = [TimeSpan]::FromSeconds(15)
    $requestContent = $null
    try {
        $requestContent = [System.Net.Http.StringContent]::new(
            $Body,
            [System.Text.Encoding]::UTF8,
            "application/json"
        )
        $httpResponse = $httpClient.PostAsync($Uri, $requestContent).GetAwaiter().GetResult()
        try {
            $content = $httpResponse.Content.ReadAsStringAsync().GetAwaiter().GetResult()
            return [PSCustomObject]@{
                StatusCode = [int]$httpResponse.StatusCode
                Content    = [string]$content
            }
        } finally {
            $httpResponse.Dispose()
        }
    } finally {
        if ($null -ne $requestContent) {
            $requestContent.Dispose()
        }
        $httpClient.Dispose()
    }
}

function Format-HttpResponseSummary {
    param([Parameter(Mandatory = $true)]$Response)

    $content = [string]$Response.Content
    $content = $content.Replace("`r", "\r").Replace("`n", "\n").Replace("`t", "\t")
    $content = [regex]::Replace($content, '[\x00-\x08\x0B\x0C\x0E-\x1F\x7F]', "?")
    if ($content.Length -gt 2048) {
        $content = $content.Substring(0, 2048) + "... [truncated]"
    }
    return "HTTP $($Response.StatusCode); body=$content"
}

function Assert-HttpServerReady {
    param(
        [Parameter(Mandatory = $true)][System.Diagnostics.Process]$Process,
        [Parameter(Mandatory = $true)][int]$Port
    )

    $deadline = [DateTime]::UtcNow.AddSeconds(20)
    while ([DateTime]::UtcNow -lt $deadline) {
        if ($Process.HasExited) {
            throw "The verification server exited before becoming ready (exit code $($Process.ExitCode))."
        }

        $client = [System.Net.Sockets.TcpClient]::new()
        try {
            $connect = $client.BeginConnect("127.0.0.1", $Port, $null, $null)
            if ($connect.AsyncWaitHandle.WaitOne(300)) {
                $client.EndConnect($connect)
                return
            }
        } catch [System.Net.Sockets.SocketException] {
        } finally {
            $client.Close()
        }
        Start-Sleep -Milliseconds 200
    }
    throw "The verification server did not listen on 127.0.0.1:$Port within 20 seconds."
}

try {
    Push-Location
    $locationPushed = $true
    Set-Location -LiteralPath $repositoryRoot
    New-Item -ItemType Directory -Path $temporaryRoot -ErrorAction Stop | Out-Null
    foreach ($tool in @("go", "psql", "pg_isready", "gofmt")) {
        if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) {
            throw "Required command '$tool' was not found on PATH."
        }
    }

    $securePassword = Read-Host "wallet_app database password" -AsSecureString
    $passwordPointer = [IntPtr]::Zero
    try {
        $passwordPointer = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($securePassword)
        $env:DB_PASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($passwordPointer)
        $env:PGPASSWORD = $env:DB_PASSWORD
    } finally {
        if ($passwordPointer -ne [IntPtr]::Zero) {
            [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($passwordPointer)
        }
        if ($null -ne $securePassword) {
            $securePassword.Dispose()
        }
    }

    $env:DB_HOST = "localhost"
    $env:DB_PORT = "5432"
    $env:DB_NAME = "wallet_transfer"
    $env:DB_USER = "wallet_app"
    $env:DB_SSLMODE = "disable"
    $env:DB_CONNECT_TIMEOUT = "5s"
    $env:TRANSFER_TIMEOUT = "10s"
    $env:RUN_POSTGRES_INTEGRATION = "1"

    Invoke-CheckedCommand "PostgreSQL readiness" "pg_isready" @(
        "-h", $env:DB_HOST, "-p", $env:DB_PORT, "-U", $env:DB_USER, "-d", $env:DB_NAME
    )
    Invoke-CheckedCommand "Apply pending migrations" "go" @("run", ".\cmd\migrate")
    Invoke-CheckedCommand "Verify migration repeatability" "go" @("run", ".\cmd\migrate")
    Invoke-CheckedCommand "Verify module checksums" "go" @("mod", "verify")

    $goFiles = @(
        Get-ChildItem -Path $repositoryRoot -Recurse -File -Filter "*.go" |
            Where-Object { $_.FullName -notmatch '[\\/](\.git|vendor)[\\/]' } |
            ForEach-Object { $_.FullName }
    )
    if ($goFiles.Count -eq 0) {
        throw "No Go source files were found for formatting verification."
    }
    $unformatted = & gofmt -l @goFiles
    if ($LASTEXITCODE -ne 0) {
        throw "gofmt failed with exit code $LASTEXITCODE."
    }
    if ($unformatted) {
        throw "gofmt reported unformatted files: $($unformatted -join ', ')"
    }
    $passes.Add("Go formatting") | Out-Null

    Invoke-CheckedCommand "go vet" "go" @("vet", "./...")
    Invoke-CheckedCommand "Go build" "go" @("build", "./...")
    Invoke-CheckedCommand "Complete Go tests and coverage" "go" @(
        "test", "-count=1", "-coverpkg=./...", "-coverprofile=$coverageProfile", "./..."
    )
    Invoke-CheckedCommand "Verbose PostgreSQL integration tests" "go" @(
        "test", "-count=1", "-v", "./tests/integration"
    )
    Invoke-CheckedCommand "Repeat PostgreSQL concurrency tests 10 times" "go" @(
        "test", "-count=10",
        "-run", "TestPostgres(ConcurrentDebitsCannotDoubleSpend|ConcurrentSameKeyDifferentPayloadsReplayOneResult|OppositeDirectionTransfersUseDeterministicLocks|TransferAPIConcurrentSameKeyReturnsOneOriginalResult|TransferAPIConcurrentDebitsCannotDoubleSpend)$",
        "./tests/integration"
    )
    Invoke-CheckedCommand "Coverage summary" "go" @("tool", "cover", "-func=$coverageProfile")

    Invoke-CheckedCommand "Seed missing development wallets without resetting balances" "psql" @(
        "-X", "-w", "-h", $env:DB_HOST, "-p", $env:DB_PORT, "-U", $env:DB_USER, "-d", $env:DB_NAME,
        "-v", "ON_ERROR_STOP=1", "-f", ".\scripts\seed_dev.sql"
    )

    $portProbe = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, $HttpPort)
    try {
        $portProbe.Start()
    } catch {
        throw "HTTP verification port $HttpPort is already in use; no existing process was stopped."
    } finally {
        if ($portProbe.Server.IsBound) {
            $portProbe.Stop()
        }
    }

    Invoke-CheckedCommand "Build live API smoke-test server" "go" @(
        "build", "-o", $serverExecutable, ".\cmd\server"
    )
    $env:HTTP_ADDR = "127.0.0.1:$HttpPort"
    $serverProcess = Start-Process -FilePath $serverExecutable -PassThru -WorkingDirectory $repositoryRoot `
        -RedirectStandardOutput $serverStdout -RedirectStandardError $serverStderr
    Assert-HttpServerReady -Process $serverProcess -Port $HttpPort

    $walletIds = @("dev-wallet-1", "dev-wallet-2", "dev-wallet-concurrency")
    $balances = @{}
    foreach ($walletId in $walletIds) {
        $balanceText = Invoke-Psql "SELECT balance FROM wallets WHERE id = '$walletId'"
        if (-not $balanceText) {
            throw "Development wallet '$walletId' is missing; seed execution did not create it."
        }
        $balances[$walletId] = [Int64]::Parse($balanceText, [System.Globalization.CultureInfo]::InvariantCulture)
    }

    $sourceWallet = $null
    $destinationWallet = $null
    foreach ($walletId in $walletIds) {
        if ($null -eq $sourceWallet -and $balances[$walletId] -gt 0) {
            $sourceWallet = $walletId
        } elseif ($null -eq $destinationWallet) {
            $destinationWallet = $walletId
        }
    }
    if ($null -eq $sourceWallet -or $null -eq $destinationWallet) {
        throw "At least two seeded development wallets are required, with a positive source balance."
    }

    $amount = [Int64]1
    $beforeSource = $balances[$sourceWallet]
    $beforeDestination = $balances[$destinationWallet]
    $idempotencyKey = "local-verify-$runId"
    $requestBody = [ordered]@{
        idempotencyKey = $idempotencyKey
        fromWalletId   = $sourceWallet
        toWalletId     = $destinationWallet
        amount         = $amount
    } | ConvertTo-Json -Compress
    $apiUri = "http://127.0.0.1:$HttpPort/transfers"
    $firstResponse = Invoke-TransferHttpPost -Uri $apiUri -Body $requestBody
    if ($firstResponse.StatusCode -ne 201) {
        throw "Live transfer expected HTTP 201; $(Format-HttpResponseSummary $firstResponse)"
    }
    try {
        $transferResult = $firstResponse.Content | ConvertFrom-Json -ErrorAction Stop
    } catch {
        throw "Live transfer response was not valid JSON; $(Format-HttpResponseSummary $firstResponse)"
    }
    if ($transferResult.status -ne "PROCESSED" -or -not $transferResult.transferId) {
        throw "Live transfer response expected status=PROCESSED and a transferId; $(Format-HttpResponseSummary $firstResponse)"
    }

    $identicalReplay = Invoke-TransferHttpPost -Uri $apiUri -Body $requestBody
    if ($identicalReplay.StatusCode -ne $firstResponse.StatusCode -or
        $identicalReplay.Content -cne $firstResponse.Content) {
        throw "Identical-payload replay did not match the original response; $(Format-HttpResponseSummary $identicalReplay)"
    }

    $changedRequest = [ordered]@{
        idempotencyKey = $idempotencyKey
        fromWalletId   = $destinationWallet
        toWalletId     = $sourceWallet
        amount         = [Int64]999999
    } | ConvertTo-Json -Compress
    $replayResponse = Invoke-TransferHttpPost -Uri $apiUri -Body $changedRequest
    if ($replayResponse.StatusCode -ne $firstResponse.StatusCode -or
        $replayResponse.Content -cne $firstResponse.Content) {
        throw "Changed-payload replay did not match the original response; $(Format-HttpResponseSummary $replayResponse)"
    }

    $afterSource = [Int64]::Parse(
        (Invoke-Psql "SELECT balance FROM wallets WHERE id = '$sourceWallet'"),
        [System.Globalization.CultureInfo]::InvariantCulture
    )
    $afterDestination = [Int64]::Parse(
        (Invoke-Psql "SELECT balance FROM wallets WHERE id = '$destinationWallet'"),
        [System.Globalization.CultureInfo]::InvariantCulture
    )
    if ($afterSource -ne ($beforeSource - $amount) -or $afterDestination -ne ($beforeDestination + $amount)) {
        throw "Live API balances did not reflect exactly one transfer."
    }
    if (($afterSource + $afterDestination) -ne ($beforeSource + $beforeDestination)) {
        throw "Live API smoke test did not conserve the selected wallets' total balance."
    }

    $transferId = [Guid]::Parse([string]$transferResult.transferId).ToString()
    $ledgerSummary = Invoke-Psql (
        "SELECT count(*) || '|' || " +
        "COALESCE(sum(amount) FILTER (WHERE entry_type = 'DEBIT'), 0)::text || '|' || " +
        "COALESCE(sum(amount) FILTER (WHERE entry_type = 'CREDIT'), 0)::text || '|' || " +
        "count(*) FILTER (WHERE entry_type = 'DEBIT' AND wallet_id = '$sourceWallet')::text || '|' || " +
        "count(*) FILTER (WHERE entry_type = 'CREDIT' AND wallet_id = '$destinationWallet')::text " +
        "FROM ledger_entries WHERE transfer_id = '$transferId'::uuid"
    )
    if ($ledgerSummary -ne "2|1|1|1|1") {
        throw "Live transfer ledger summary was '$ledgerSummary', expected exactly two correctly directed balanced entries."
    }
    $transferCount = Invoke-Psql "SELECT count(*) FROM transfers WHERE idempotency_key = '$idempotencyKey'"
    if ($transferCount -ne "1") {
        throw "Idempotency key produced $transferCount transfer rows, expected one."
    }

    $lowBalanceText = Invoke-Psql "SELECT balance FROM wallets WHERE id = 'dev-wallet-low-balance'"
    $lowBalance = [Int64]::Parse($lowBalanceText, [System.Globalization.CultureInfo]::InvariantCulture)
    if ($lowBalance -eq [Int64]::MaxValue) {
        throw "Cannot demonstrate insufficient funds because dev-wallet-low-balance is already at BIGINT maximum."
    }
    $failureAmount = [Int64]($lowBalance + [Int64]1)
    if ($failureAmount -le $lowBalance) {
        throw "Insufficient-funds request amount $failureAmount is not greater than the live source balance $lowBalance."
    }
    $beforeFailureDestination = [Int64]::Parse(
        (Invoke-Psql "SELECT balance FROM wallets WHERE id = '$destinationWallet'"),
        [System.Globalization.CultureInfo]::InvariantCulture
    )
    $failureKey = "local-verify-insufficient-$runId"
    $failureBody = [ordered]@{
        idempotencyKey = $failureKey
        fromWalletId   = "dev-wallet-low-balance"
        toWalletId     = $destinationWallet
        amount         = $failureAmount
    } | ConvertTo-Json -Compress
    $failureResponse = Invoke-TransferHttpPost -Uri $apiUri -Body $failureBody
    if ($failureResponse.StatusCode -ne 422) {
        throw "Insufficient-funds smoke request expected HTTP 422 (source balance=$lowBalance, amount=$failureAmount); $(Format-HttpResponseSummary $failureResponse)"
    }
    try {
        $failureResult = $failureResponse.Content | ConvertFrom-Json -ErrorAction Stop
    } catch {
        throw "Insufficient-funds response was not valid JSON (source balance=$lowBalance, amount=$failureAmount); $(Format-HttpResponseSummary $failureResponse)"
    }
    if ($failureResult.status -ne "FAILED" -or $failureResult.error.code -ne "INSUFFICIENT_FUNDS") {
        $actualStatus = [string]$failureResult.status
        $actualCode = [string]$failureResult.error.code
        throw "Insufficient-funds response expected status=FAILED and error.code=INSUFFICIENT_FUNDS; got status='$actualStatus', error.code='$actualCode' (source balance=$lowBalance, amount=$failureAmount); $(Format-HttpResponseSummary $failureResponse)"
    }
    $failureReplay = Invoke-TransferHttpPost -Uri $apiUri -Body $failureBody
    if ($failureReplay.StatusCode -ne $failureResponse.StatusCode -or
        $failureReplay.Content -cne $failureResponse.Content) {
        throw "Insufficient-funds replay did not match the original response; $(Format-HttpResponseSummary $failureReplay)"
    }
    $failureLedgerCount = Invoke-Psql (
        "SELECT count(*) FROM ledger_entries le JOIN transfers t ON t.id = le.transfer_id " +
        "WHERE t.idempotency_key = '$failureKey'"
    )
    if ($failureLedgerCount -ne "0") {
        throw "Terminal insufficient-funds failure created $failureLedgerCount ledger entries."
    }
    $afterFailureSource = Invoke-Psql "SELECT balance FROM wallets WHERE id = 'dev-wallet-low-balance'"
    $afterFailureDestination = Invoke-Psql "SELECT balance FROM wallets WHERE id = '$destinationWallet'"
    if ($afterFailureSource -ne $lowBalanceText -or $afterFailureDestination -ne "$beforeFailureDestination") {
        throw "Insufficient-funds request changed a wallet balance."
    }
    $passes.Add("Live API successful transfer, identical/changed-payload replay, balanced ledger, and conserved balances") | Out-Null
    $passes.Add("Live API insufficient-funds 422, exact failure replay, and no financial side effects") | Out-Null
    Write-Host "Note: smoke tests intentionally leave one one-unit transfer plus one terminal failure record; balances are never reset."
}
catch {
    $failure = $_.Exception.Message
    Write-Host "[FAIL] $failure" -ForegroundColor Red
}
finally {
    if ($null -ne $serverProcess) {
        try {
            if (-not $serverProcess.HasExited) {
                $serverProcess.Kill()
                if (-not $serverProcess.WaitForExit(5000)) {
                    throw "Verification server process $($serverProcess.Id) did not stop within five seconds."
                }
            }
        } catch {
            Write-Host "[FAIL] Could not safely stop verification server process: $($_.Exception.Message)" -ForegroundColor Red
            if ($null -eq $failure) {
                $failure = "Could not safely stop the verification server process."
            }
        }
        $serverProcess.Dispose()
    }

    foreach ($name in $environmentNames) {
        [Environment]::SetEnvironmentVariable($name, $originalEnvironment[$name], "Process")
    }

    if ($locationPushed) {
        Pop-Location
    }

    if (Test-Path -LiteralPath $temporaryRoot) {
        try {
            Remove-Item -LiteralPath $temporaryRoot -Recurse -Force -ErrorAction Stop
        } catch {
            Write-Host "[FAIL] Could not remove temporary verification files: $($_.Exception.Message)" -ForegroundColor Red
            if ($null -eq $failure) {
                $failure = "Could not remove temporary verification files."
            }
        }
    }
}

if ($null -ne $failure) {
    Write-Host "Verification FAILED. Passed checks before failure: $($passes.Count)." -ForegroundColor Red
    exit 1
}

Write-Host "Verification PASS: $($passes.Count) checks completed." -ForegroundColor Green
foreach ($pass in $passes) {
    Write-Host "  PASS $pass"
}
exit 0
