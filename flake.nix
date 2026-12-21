{
  description = "mcmod-downloader - GitHub Releases Minecraft Mod manager for Prism Launcher";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      linuxFyneDeps = pkgs:
        pkgs.lib.optionals pkgs.stdenv.hostPlatform.isLinux [
          pkgs.libGL
          pkgs.libxkbcommon
          pkgs.wayland
          pkgs.libx11
          pkgs.libxcursor
          pkgs.libxrandr
          pkgs.libxinerama
          pkgs.libxi
          pkgs.libxxf86vm
        ];
    in
    {
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          nativeBuildInputs = [
            pkgs.go
            pkgs.gopls
            pkgs.pkg-config
            pkgs.gcc
            pkgs.migu
          ] ++ pkgs.lib.optionals pkgs.stdenv.hostPlatform.isLinux [
            pkgs.xvfb-run
          ];

          buildInputs = linuxFyneDeps pkgs;

          shellHook = ''
            export MCMOD_DEFAULT_JP_FONT="${pkgs.migu}/share/fonts/truetype/migu/migu-1p-regular.ttf"
          '';
        };
      });

      packages = forAllSystems (pkgs: {
        default = pkgs.buildGoModule {
          pname = "mcmod-downloader";
          version = "0.1.0";
          src = self;

          subPackages = [ "cmd/mcmod-downloader" ];

          vendorHash = "sha256-Y4JIMb0zwQEbf0HejtLJQwk1OtOJDHayg3DJ/d93P8s=";

          nativeBuildInputs = [
            pkgs.pkg-config
            pkgs.makeWrapper
          ];

          buildInputs = linuxFyneDeps pkgs;

          postInstall = ''
            wrapProgram "$out/bin/mcmod-downloader" \
              --set-default MCMOD_DEFAULT_JP_FONT "${pkgs.migu}/share/fonts/truetype/migu/migu-1p-regular.ttf"
          '';
        };
      });
    };
}
