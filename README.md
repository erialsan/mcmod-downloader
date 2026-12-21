# mcmod-downloader

GitHub Releases で配布されている Minecraft Mod を Prism Launcher インスタンス向けに管理・更新する Go + Fyne 製デスクトップアプリです。

## インストール

### NixOS (Flake)

#### 1. `environment.systemPackages` に直接追加する

システム設定の `flake.nix`:

```nix
{
  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    mcmod-downloader.url = "github:erialsan/mcmod-downloader";
  };

  outputs = { self, nixpkgs, mcmod-downloader, ... }: {
    nixosConfigurations.my-host = nixpkgs.lib.nixosSystem {
      system = "x86_64-linux";
      specialArgs = { inherit mcmod-downloader; };
      modules = [
        ./configuration.nix
      ];
    };
  };
}
```

`configuration.nix`:

```nix
{ pkgs, mcmod-downloader, ... }: {
  environment.systemPackages = [
    mcmod-downloader.packages.${pkgs.stdenv.hostPlatform.system}.mcmod-downloader
  ];
}
```

#### 2. Overlay 経由で追加する

`flake.nix` の `modules` に `overlays.default` を登録すると `pkgs.mcmod-downloader` として利用できます。

```nix
{
  outputs = { self, nixpkgs, mcmod-downloader, ... }: {
    nixosConfigurations.my-host = nixpkgs.lib.nixosSystem {
      system = "x86_64-linux";
      modules = [
        ({ ... }: {
          nixpkgs.overlays = [ mcmod-downloader.overlays.default ];
        })
        ./configuration.nix
      ];
    };
  };
}
```

`configuration.nix`:

```nix
{ pkgs, ... }: {
  environment.systemPackages = [
    pkgs.mcmod-downloader
  ];
}
```

#### 3. Home Manager でインストールする

```nix
{ pkgs, mcmod-downloader, ... }: {
  home.packages = [
    mcmod-downloader.packages.${pkgs.stdenv.hostPlatform.system}.mcmod-downloader
  ];
}
```

#### 4. Cachix バイナリキャッシュの利用（任意・推奨）

[Cachix の公開キャッシュ (`erialsan`)](https://app.cachix.org/cache/erialsan) を設定すると、`x86_64-linux` / `aarch64-linux` 向けのビルド済みバイナリをそのまま取得できます。`cachix use erialsan` を実行するか、NixOS の設定に次を追加してください。

```nix
nix.settings = {
  extra-substituters = [ "https://erialsan.cachix.org" ];
  extra-trusted-public-keys = [
    "erialsan.cachix.org-1:TCJo1GXMp1biAoY2SaghfNK7W4kXGvymlJmJ4cIPNG4="
  ];
};
```

> キャッシュを利用するには、この input の `nixpkgs` を `follows` で上書きしないでください（評価結果のハッシュが変わりキャッシュミスします）。

#### 5. 一時実行 / ユーザープロファイルへのインストール

```bash
# インストールせずにそのまま起動
nix run github:erialsan/mcmod-downloader

# ユーザープロファイルへインストール
nix profile install github:erialsan/mcmod-downloader
```

> Nix パッケージには日本語フォント (`migu`) の既定パス設定および Linux 用 `.desktop` エントリが含まれています。

---

### GitHub Releases（Linux / macOS / Windows）

[GitHub Releases](https://github.com/erialsan/mcmod-downloader/releases) から対象プラットフォーム向けのアーカイブをダウンロードして展開してください。

| プラットフォーム | アーカイブ | 備考 |
| --- | --- | --- |
| Linux (`x86_64` / `arm64`) | `mcmod-downloader_<tag>_linux_<arch>.tar.gz` | 古い glibc 環境との互換性のため Ubuntu 24.04 でビルド |
| macOS (`arm64` / `amd64`) | `mcmod-downloader_<tag>_darwin_<arch>.tar.gz` | Apple Silicon / Intel 対応 |
| Windows (`amd64`) | `mcmod-downloader_<tag>_windows_amd64.zip` | GUI バイナリ (`-H=windowsgui`) |

チェックサム検証例 (Linux / macOS):

```bash
sha256sum -c SHA256SUMS.txt --ignore-missing
```

---

## 開発・ローカルビルド

### Nix を使用する場合（推奨）

Fyne のビルドに必要な CGO / OpenGL / X11 / Wayland ライブラリは `flake.nix` の devShell に含まれています。

```bash
nix develop
go test -race ./...
go build ./cmd/mcmod-downloader
```

### Ubuntu / Debian 系で直接ビルドする場合

```bash
sudo apt-get update
sudo apt-get install -y pkg-config libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev

go test -race ./...
go build ./cmd/mcmod-downloader
```

---

## CI / リリース / Cachix 設定

- **CI ([`.github/workflows/ci.yml`](.github/workflows/ci.yml))**:
  - `main` への push・Pull Request 時に、Ubuntu 26.04 / macOS / Windows で `go vet`・`go test`・`go build` を実行します。
  - Ubuntu 26.04 (`x86_64-linux`) / Ubuntu 26.04 ARM (`aarch64-linux`) で `nix flake check`・`nix build` を実行し、既定ブランチのビルド成功時にランタイムクロージャを Cachix (`erialsan`) へ push します（PR ではキャッシュ読み取りのみ行い push しません）。
- **リリース ([`.github/workflows/release.yml`](.github/workflows/release.yml))**:
  - `v*` タグ（例: `v0.1.0`）を push すると自動実行されます。
  - Linux バイナリ (`amd64` / `arm64`) は glibc 互換性確保のため **Ubuntu 24.04** でビルドします。
  - macOS (`arm64` / `amd64`)・Windows (`amd64`) バイナリも合わせてビルドし、`SHA256SUMS.txt` とともに GitHub Release を自動作成します。
  - Ubuntu 26.04 (`x86_64-linux` / `aarch64-linux`) 上で Nix Flake のビルド検証および Cachix への push も合わせて実行します。

### GitHub Actions シークレット設定

`erialsan/mcmod-downloader` の Cachix 配信先は `erialsan` です。GitHub リポジトリの **Settings → Secrets and variables → Actions** で、Cachix の書き込み用トークンをシークレット `CACHIX_AUTH_TOKEN` に登録してください。

フォークでは `CACHIX_CACHE_NAME` 変数が未設定ならキャッシュ操作をスキップしてビルドのみ実行します。独自キャッシュへ配信する場合は、リポジトリ変数 `CACHIX_CACHE_NAME` とシークレット `CACHIX_AUTH_TOKEN` を設定してください。

### リリース手順

1. 必要に応じて `flake.nix` の `version`（および依存変更時は `vendorHash`）を更新してコミット
2. タグを作成して push:
   ```bash
   git tag v0.1.0
   git push origin v0.1.0
   ```
