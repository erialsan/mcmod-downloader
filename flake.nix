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
      fastStdenv = pkgs:
        if pkgs.stdenv.hostPlatform.isLinux then
          pkgs.stdenvAdapters.useMoldLinker pkgs.clangStdenv
        else
          pkgs.stdenv;
    in
    {
      devShells = forAllSystems (pkgs:
        let
          stdenv = fastStdenv pkgs;
        in
        {
          default = (pkgs.mkShell.override { inherit stdenv; }) {
            nativeBuildInputs = [
              pkgs.go
              pkgs.gopls
              pkgs.pkg-config
              pkgs.migu
            ] ++ pkgs.lib.optionals pkgs.stdenv.hostPlatform.isLinux [
              pkgs.xvfb-run
            ];

            buildInputs = linuxFyneDeps pkgs;

            shellHook = ''
              export MCMOD_DEFAULT_JP_FONT="${pkgs.migu}/share/fonts/truetype/migu/migu-1p-regular.ttf"
            '';
          };
        }
      );

      packages = forAllSystems (pkgs:
        let
          isLinux = pkgs.stdenv.hostPlatform.isLinux;
          stdenv = fastStdenv pkgs;
          buildGoModule = pkgs.buildGoModule.override { inherit stdenv; };
          mcmod-downloader = buildGoModule {
            pname = "mcmod-downloader";
            version = "0.1.0";
            src = pkgs.lib.fileset.toSource {
              root = ./.;
              fileset = pkgs.lib.fileset.unions [
                ./go.mod
                ./go.sum
                ./cmd
                ./internal
              ];
            };

            subPackages = [ "cmd/mcmod-downloader" ];

            vendorHash = "sha256-Y4JIMb0zwQEbf0HejtLJQwk1OtOJDHayg3DJ/d93P8s=";

            nativeBuildInputs = [
              pkgs.pkg-config
              pkgs.makeWrapper
            ] ++ pkgs.lib.optionals isLinux [
              pkgs.copyDesktopItems
            ];

            buildInputs = linuxFyneDeps pkgs;

            desktopItems = pkgs.lib.optionals isLinux [
              (pkgs.makeDesktopItem {
                name = "mcmod-downloader";
                exec = "mcmod-downloader";
                desktopName = "MC Mod Downloader";
                comment = "GitHub Releases Minecraft Mod manager for Prism Launcher";
                categories = [ "Game" ];
              })
            ];

            postInstall = ''
              wrapProgram "$out/bin/mcmod-downloader" \
                --set-default MCMOD_DEFAULT_JP_FONT "${pkgs.migu}/share/fonts/truetype/migu/migu-1p-regular.ttf"
            '';

            meta = {
              description = "GitHub Releases Minecraft Mod manager for Prism Launcher";
              homepage = "https://github.com/erialsan/mcmod-downloader";
              license = pkgs.lib.licenses.gpl3Plus;
              mainProgram = "mcmod-downloader";
              platforms = pkgs.lib.platforms.unix;
            };
          };
        in
        {
          inherit mcmod-downloader;
          default = mcmod-downloader;
        }
      );

      apps = forAllSystems (pkgs: {
        default = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.mcmod-downloader}/bin/mcmod-downloader";
          meta = self.packages.${pkgs.stdenv.hostPlatform.system}.mcmod-downloader.meta;
        };
      });

      overlays.default = final: _prev: {
        mcmod-downloader = self.packages.${final.stdenv.hostPlatform.system}.mcmod-downloader;
      };
    };
}
