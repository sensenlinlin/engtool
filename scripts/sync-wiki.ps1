#requires -Version 5.1
<#
.SYNOPSIS
    把仓库内的 wiki/ 目录同步到 Gitee Wiki 与 GitHub Wiki 仓库（以及可选的 AtomGit Wiki 镜像仓库）。

.DESCRIPTION
    wiki/ 是 Wiki 内容的单一事实来源。每次修改代码或文档后：
      1) 先提交并推送主仓库（wiki/ 随代码一起走）；
      2) 运行本脚本，把 wiki/*.md 推送到 Gitee Wiki（<owner>/<repo>.wiki.git）
         与 GitHub Wiki（<owner>/<repo>.wiki.git）。

    认证信息只放在环境变量里，不出现在命令行历史或脚本中：
      $env:GITEE_OWNER   = "sensenlin"
      $env:GITEE_TOKEN   = "<Gitee 私人令牌>"
      $env:GITHUB_OWNER  = "sensenlinlin"
      $env:GITHUB_TOKEN  = "<GitHub 经典 PAT，repo 权限>"
      ./scripts/sync-wiki.ps1

    需要先在对应仓库页面开启并初始化一次 Wiki（创建首个页面）。未提供令牌的站点自动跳过。

.PARAMETER Owner
    Gitee 用户名/组织名；默认取环境变量 GITEE_OWNER。

.PARAMETER Repo
    仓库名，默认 engtool（对应 Wiki 仓库 <repo>.wiki.git）。

.PARAMETER Token
    Gitee 私人令牌；默认取环境变量 GITEE_TOKEN。

.PARAMETER GitHubOwner
    GitHub 用户名/组织名；默认取环境变量 GITHUB_OWNER。

.PARAMETER GitHubToken
    GitHub 经典 PAT（repo 权限）；默认取环境变量 GITHUB_TOKEN。

.PARAMETER AtomGitUrl
    可选：AtomGit（或任意 git 托管）Wiki 镜像仓库的完整 URL，例如
    https://<user>:<token>@atomgit.com/<owner>/engtool.wiki.git

.EXAMPLE
    $env:GITEE_OWNER="sensenlin"; $env:GITEE_TOKEN="xxxx"; $env:GITHUB_OWNER="sensenlinlin"; $env:GITHUB_TOKEN="yyyy"; ./scripts/sync-wiki.ps1
#>
param(
    [string]$Owner = $env:GITEE_OWNER,
    [string]$Repo = "engtool",
    [string]$Token = $env:GITEE_TOKEN,
    [string]$GitHubOwner = $env:GITHUB_OWNER,
    [string]$GitHubToken = $env:GITHUB_TOKEN,
    [string]$AtomGitUrl = $env:ATOMGIT_WIKI_URL,
    [string]$WikiDir = (Join-Path $PSScriptRoot "..\wiki")
)

$ErrorActionPreference = "Stop"

function Fail([string]$msg) {
    Write-Host "[sync-wiki] 失败: $msg" -ForegroundColor Red
    exit 1
}

function Sync-WikiRepo([string]$name, [string]$remoteUrl) {
    # git 会在 stderr 输出换行提示；避免 PS 5.1 在 Stop 模式下将其当作终止错误
    $ErrorActionPreference = "Continue"
    $work = Join-Path ([System.IO.Path]::GetTempPath()) ("engtool-wiki-" + $name + "-" + [Guid]::NewGuid().ToString("N"))
    New-Item -ItemType Directory -Path $work | Out-Null
    try {
        Write-Host "[sync-wiki] 克隆 $name Wiki ..."
        $env:GIT_TERMINAL_PROMPT = "0"
        $cloned = $false
        for ($try = 1; $try -le 3; $try++) {
            git clone --quiet $remoteUrl $work 2>$null
            if ($LASTEXITCODE -eq 0) { $cloned = $true; break }
            Get-ChildItem -Path $work -Force -ErrorAction SilentlyContinue | ForEach-Object { Remove-Item -LiteralPath $_.FullName -Recurse -Force -ErrorAction SilentlyContinue }
            Start-Sleep -Seconds 3
        }
        if (-not $cloned) {
            throw "克隆 $name Wiki 仓库失败。请确认：1) 已在 $name 仓库页面开启并初始化 Wiki；2) 令牌有效且有 wiki 权限；3) 仓库地址正确（网络代理偶发 502 时重试）。"
        }
        # 用 wiki/ 覆盖所有 Markdown 页面（_Sidebar.md 等以下划线开头的页面同样保留）
        Get-ChildItem -Path $work -Force | Where-Object { $_.Name -ne ".git" } | ForEach-Object { Remove-Item -LiteralPath $_.FullName -Recurse -Force -ErrorAction SilentlyContinue }
        $files = Get-ChildItem -Path $WikiDir -Filter "*.md" -File
        if (-not $files -or $files.Count -eq 0) { throw "wiki 目录下没有任何 .md 文件: $WikiDir" }
        foreach ($f in $files) { Copy-Item $f.FullName (Join-Path $work $f.Name) -Force }

        Push-Location $work
        try {
            git add -A 2>$null
            $status = git status --porcelain
            if (-not $status) {
                Write-Host "[sync-wiki] $name Wiki 内容无变化，跳过提交。"
                return
            }
            git -c user.name="engtool-bot" -c user.email="engtool-bot@users.noreply.github.com" commit --quiet -m ("docs(wiki): sync from wiki/ {0}" -f (Get-Date -Format "yyyy-MM-dd HH:mm")) 2>$null
            git push --quiet origin HEAD 2>$null
            if ($LASTEXITCODE -ne 0) { throw "推送 $name Wiki 失败。" }
            Write-Host "[sync-wiki] 已推送 $name Wiki（$($files.Count) 个页面）。" -ForegroundColor Green
        } finally {
            Pop-Location
        }
    } finally {
        Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
    }
}

if (-not (Test-Path $WikiDir)) { Fail "找不到 wiki 目录: $WikiDir" }
if (-not (Get-Command git -ErrorAction SilentlyContinue)) { Fail "未找到 git 命令" }

$failed = @()

if ($Owner -and $Token) {
    $url = "https://${Owner}:${Token}@gitee.com/${Owner}/${Repo}.wiki.git"
    try {
        Sync-WikiRepo "gitee" $url
    } catch {
        $failed += "gitee"
        Write-Host ("[sync-wiki] Gitee 同步失败: " + $_.Exception.Message + " (line " + $_.InvocationInfo.ScriptLineNumber + ")") -ForegroundColor Yellow
        Write-Host "[sync-wiki] 主仓库中的 wiki/ 已更新；可修复授权后重新运行本脚本。" -ForegroundColor Yellow
    }
} else {
    Write-Host "[sync-wiki] 未提供 GITEE_OWNER / GITEE_TOKEN，跳过 Gitee Wiki 同步（仅本地 wiki/ 生效）。" -ForegroundColor Yellow
}

if ($GitHubOwner -and $GitHubToken) {
    $ghUrl = "https://${GitHubOwner}:${GitHubToken}@github.com/${GitHubOwner}/${Repo}.wiki.git"
    try {
        Sync-WikiRepo "github" $ghUrl
    } catch {
        $failed += "github"
        Write-Host ("[sync-wiki] GitHub 同步失败: " + $_.Exception.Message + " (line " + $_.InvocationInfo.ScriptLineNumber + ")") -ForegroundColor Yellow
        Write-Host "[sync-wiki] 主仓库中的 wiki/ 已更新；可修复授权后重新运行本脚本。" -ForegroundColor Yellow
    }
} else {
    Write-Host "[sync-wiki] 未提供 GITHUB_OWNER / GITHUB_TOKEN，跳过 GitHub Wiki 同步（仅本地 wiki/ 生效）。" -ForegroundColor Yellow
}

if ($AtomGitUrl) {
    try {
        Sync-WikiRepo "atomgit" $AtomGitUrl
    } catch {
        $failed += "atomgit"
        Write-Host ("[sync-wiki] AtomGit 镜像同步失败: " + $_.Exception.Message) -ForegroundColor Yellow
    }
} else {
    Write-Host "[sync-wiki] 未提供 AtomGitUrl，跳过 AtomGit Wiki 镜像（主仓库 wiki/ 目录即为其内容）。"
}

if ($failed.Count -gt 0) { exit 1 }
exit 0
