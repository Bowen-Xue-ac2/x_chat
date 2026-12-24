param(
    [ValidateSet('app','test','vet','upstream')][string]$Target='app',
    [string]$GoRoot,
    [string]$HubRoot
)
$ErrorActionPreference='Stop'
$commit='1d57a4017d6896983944cf026be496ec93bc314c'
$out=Join-Path $PSScriptRoot 'out'
$ref=Join-Path $out 'source-reference\wechat-cli-1d57a4017d'
$work=Join-Path $out 'overlay'
$utf8=New-Object Text.UTF8Encoding($false)
$oldGo=@{}
foreach($name in 'GOROOT','GOWORK','CGO_ENABLED','GOTOOLCHAIN','GOTMPDIR','GOCACHE','TMP','TEMP'){
    $oldGo[$name]=[Environment]::GetEnvironmentVariable($name,'Process')
}
try {
$pinnedSdk=Join-Path $out 'toolchain\go'
if(!$GoRoot -and (Test-Path -LiteralPath (Join-Path $pinnedSdk 'bin\go.exe'))){$GoRoot=$pinnedSdk}
if($GoRoot){
    $env:GOROOT=(Resolve-Path -LiteralPath $GoRoot).Path
    $go=Join-Path $env:GOROOT 'bin\go.exe'
    if(!(Test-Path -LiteralPath $go -PathType Leaf)){throw 'Pass the SDK directory to -GoRoot.'}
}else{
    $go=(Get-Command go.exe -ErrorAction Stop).Source
}
$env:GOWORK='off';$env:CGO_ENABLED='0';$env:GOTOOLCHAIN='local'
$buildTmp=Join-Path $out 'build-tmp'
$buildCache=Join-Path $out 'go-cache'
foreach($dir in @($out,$work,$buildTmp,$buildCache,(Split-Path -Parent $ref))){
    if(!(Test-Path -LiteralPath $dir)){[void](New-Item -ItemType Directory -Path $dir)}
}
$env:GOTMPDIR=$buildTmp
$env:GOCACHE=$buildCache
$env:TEMP=$buildTmp
$env:TMP=$buildTmp
if(!(Test-Path -LiteralPath $ref)){
    git clone --no-checkout --filter=blob:none --no-tags https://github.com/kevmo314/wechat-cli.git $ref
    if($LASTEXITCODE){throw 'Cannot fetch the pinned client'}
    git -C $ref checkout --detach $commit
    if($LASTEXITCODE){throw 'Cannot check out the pinned client'}
}
if((git -C $ref rev-parse HEAD) -ne $commit -or (git -C $ref status --porcelain --untracked-files=all)){
    throw 'The upstream tree must match the pinned revision with no local edits.'
}
# Go matches absolute overlay keys case-sensitively even on Windows. Use the
# module directory as Go sees it when invoked from this PowerShell session.
Push-Location -LiteralPath $ref
try {
    $modPath=& $go env GOMOD
    if($LASTEXITCODE -or !$modPath -or $modPath -ine (Join-Path $ref 'go.mod')){throw 'Unexpected module directory'}
    $ref=Split-Path -Parent $modPath
}finally{Pop-Location}
$mapping=@{}
function Set-XChatOverlayFile([string]$name,[string]$body){
    $dest=Join-Path $work $name
    [IO.File]::WriteAllText($dest,$body,$utf8)
    $mapping[(Join-Path $ref $name)]=$dest
}
function Read-XChatUpstream([string]$name){
    return [IO.File]::ReadAllText((Join-Path $ref $name)).Replace([string][char]13,'')
}
# Overlay local presentation, storage, and conversation-scoped deduplication.
# The transport, login protocol, verification and server reply handling stay upstream.
$main=Read-XChatUpstream 'main.go'
Set-XChatOverlayFile 'main.go' ($main.Replace('func main() {','func upstreamCLI() {'))
$native=Read-XChatUpstream 'native_cli.go'
$native=$native.Replace('data, err := os.ReadFile(filepath.Join(s.dir, name))','data, err := readProtectedRecord(filepath.Join(s.dir, name))')
$native=$native.Replace('data, err := json.Marshal(value)','data, err := protectedRecord(value)')
# A renewal must leave the previous state in place until the same account
# completes the ordinary phone-approved login.
$native=$native -replace 'if state\.Account != nil \{(?=\s+return errors\.New\("already logged)', 'if state.Account != nil && !xRenewRequested(ctx) {'
$save='if err = s.save("state.json", nativeState{Account: account}); err != nil {'
$native=$native.Replace($save,'if err = xCheckRenewal(state.Account, account); err != nil {return err}'+[char]10+[char]9+$save)
if(!$native.Contains('xRenewRequested(ctx)') -or !$native.Contains('xCheckRenewal(')){throw 'Missing renewal validation'}
# Match only the start of each user-facing login string in the pinned tree.
$native=$native -replace '"Native login complete\.[^"\n]*"', '"x_chat · 已完成微信授权。"'
$native=$native -replace '"Experimental Android tablet[^"\n]*"', '"非官方平板会话 · 可能影响已登录平板。"'
$native=$native -replace '"Native desktop login[^"\n]*"', '"非官方电脑会话 · 请在手机上核验设备后确认。"'
$native=$native -replace '"Scanned;[^"\n]*"', '"已扫码 · 等待手机确认。"'
$native=$native -replace '"Phone approved;[^"\n]*"', '"手机已确认 · 正在验证会话…"'
if(!$native.Contains('readProtectedRecord(') -or !$native.Contains('protectedRecord(value)')){throw 'Unexpected upstream storage interface'}
Set-XChatOverlayFile 'native_cli.go' $native
$service=Read-XChatUpstream 'chat_service.go'
$service=$service.Replace('seen := map[string]int{}','seen := map[[2]string]int{}').Replace('seen[m.ID]','seen[[2]string{m.Peer, m.ID}]')
if(!$service.Contains('seen[[2]string{m.Peer, m.ID}]')){throw 'Unexpected snapshot format'}
Set-XChatOverlayFile 'chat_service.go' $service
$attachments=Read-XChatUpstream 'attachments.go'
$attachments=$attachments.Replace('c.owner + "/" + m.ID','c.owner + "/" + m.Peer + "/" + m.ID')
if(!$attachments.Contains('c.owner + "/" + m.Peer + "/" + m.ID')){throw 'Unexpected attachment key format'}
Set-XChatOverlayFile 'attachments.go' $attachments
$tui=Read-XChatUpstream 'tui.go'
$tui=$tui.Replace('s, err := openNativeStore(store)','s, err := xOpenStore(store)').Replace('m.profileMenu = true','m.notice = "Use x_chat --desktop or x_chat --tablet from the terminal"')
$tui=$tui.Replace('title := "WeChat"','title := "x_chat"').Replace('WeChat — %d unread','x_chat — %d unread').Replace('File Transfer','文件传输助手')
$tui=$tui.Replace('m.syncErr = chatSafeText(msg.Err.Error())','m.syncErr = xFailure(msg.Err)')
$tui=$tui.Replace('chatSafeText(msg.Err.Error())','xFailure(msg.Err)')
$tui=$tui.Replace('m.seen[v.ID]','m.seen[v.Peer + "\x00" + v.ID]').Replace('if m.messages[i].ID == v.ID {','if m.messages[i].ID == v.ID && m.messages[i].Peer == v.Peer {')
Set-XChatOverlayFile 'tui.go' $tui
$qr=Read-XChatUpstream 'qr.go'
$qr=$qr -replace '(?m)^(\s*)(if _, err = fmt\.Fprintln\(out, "Scan this QR[^"\n]*"\); err != nil \{)', '$1if xQRView != nil { return xQRView(code.Bitmap()) }; $2'
if(!$qr.Contains('return xQRView(code.Bitmap())')){throw 'QR renderer is not bound'}
$qr=$qr.Replace('if _, err = fmt.Fprintln(out, payload); err != nil {','if _, err = fmt.Fprintln(out, "x_chat · 请在手机微信上完成确认。"); err != nil {')
if($qr.Contains('fmt.Fprintln(out, payload)')){throw 'Unexpected QR display code'}
Set-XChatOverlayFile 'qr.go' $qr
foreach($file in (Get-ChildItem -LiteralPath $PSScriptRoot -Filter 'xchat*.go' -File)){
    $mapping[(Join-Path $ref $file.Name)]=$file.FullName
}
# vet needs a real working directory even when every file is overlaid.
[void][IO.Directory]::CreateDirectory((Join-Path $ref 'internal\xslack'))
foreach($file in (Get-ChildItem -LiteralPath (Join-Path $PSScriptRoot 'slack') -Filter '*.go' -File)){
    $mapping[(Join-Path $ref ("internal\xslack\"+$file.Name))]=$file.FullName
}
foreach($pkg in 'cli','console'){
    $prefix="internal\xslack\$pkg"
    [void][IO.Directory]::CreateDirectory((Join-Path $ref $prefix))
    foreach($file in (Get-ChildItem -LiteralPath (Join-Path $PSScriptRoot "slack\$pkg") -Filter '*.go' -File)){
        $mapping[(Join-Path $ref "$prefix\$($file.Name)")]=$file.FullName
    }
}
$mod=Join-Path $PSScriptRoot 'go.mod'
if($HubRoot){
    $hub=(Resolve-Path -LiteralPath $HubRoot).Path
    if((Get-Content -LiteralPath (Join-Path $hub 'go.mod') -TotalCount 1) -ne 'module github.com/Bowen-Xue-ac2/x_work'){throw 'Expected X_WORK source directory'}
    $mod=Join-Path $work 'beta.mod'
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'go.mod') -Destination $mod -Force
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'go.sum') -Destination (Join-Path $work 'beta.sum') -Force
    & $go mod edit "-replace=github.com/Bowen-Xue-ac2/x_work=$hub" $mod
    if($LASTEXITCODE){throw 'Local X_WORK module unavailable'}
}
$overlay=Join-Path $work 'files.json'
[IO.File]::WriteAllText($overlay,(@{Replace=$mapping}|ConvertTo-Json -Depth 4),$utf8)
Push-Location -LiteralPath $ref
try{
    & $go mod verify -modfile $mod
    if($LASTEXITCODE){throw 'Go module verification failed'}
    if($Target -ne 'upstream'){
        $inputs=& $go list -mod=readonly -modfile $mod -overlay $overlay -buildvcs=false -f '{{range .GoFiles}}{{println .}}{{end}}' .
        if($LASTEXITCODE -or 'xchat_main.go' -notin $inputs -or 'xchat_desk.go' -notin $inputs){throw 'Go did not load the x_chat overlay'}
    }
    switch($Target){
        'test' {
            & $go test -mod=readonly -modfile $mod -overlay $overlay -count=1 ./internal/xslack ./internal/xslack/cli ./internal/xslack/console
            if($LASTEXITCODE){throw 'x_chat Slack tests failed'}
            & $go test -mod=readonly -modfile $mod -overlay $overlay -count=1 -run '^TestXChat' -v .
        }
        'upstream' {& $go test -mod=readonly -count=1 .}
        'vet' {& $go vet -mod=readonly -modfile $mod -overlay $overlay . ./internal/xslack ./internal/xslack/cli ./internal/xslack/console}
        default {
            $candidate=Join-Path $work 'x_chat-build.exe'
            $base=Join-Path $PSScriptRoot '.local'
            $ldflags='-s -w -X "main.xPrivateBase='+$base+'"'
            & $go build -mod=readonly -modfile $mod -overlay $overlay -trimpath -buildvcs=false -ldflags $ldflags -o $candidate .
            if($LASTEXITCODE){throw 'x_chat build failed'}
            $mainSource=[IO.File]::ReadAllText((Join-Path $PSScriptRoot 'xchat_main.go'))
            $version=[regex]::Match($mainSource,'(?m)^const xVersion = "([^"]+)"').Groups[1].Value
            $banner=& $candidate --version
            if($LASTEXITCODE -or !$version -or $banner -cne "x_chat $version"){throw 'Built executable did not identify as x_chat'}
            Copy-Item -LiteralPath $candidate -Destination (Join-Path $out 'x_chat.exe') -Force
            Write-Output "Built $banner"
        }
    }
    if($LASTEXITCODE){throw "x_chat $Target failed"}
}finally{Pop-Location}
}finally{
    foreach($name in $oldGo.Keys){[Environment]::SetEnvironmentVariable($name,$oldGo[$name],'Process')}
}
