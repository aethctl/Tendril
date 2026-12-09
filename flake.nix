{
  description = "Tendril, a native GitHub desktop client for Linux";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});

      # Gio links against these at build time and loads EGL, Vulkan and the
      # Wayland or X11 client libraries at run time.
      guiLibs = pkgs: with pkgs; [
        wayland
        libxkbcommon
        libGL
        libglvnd
        vulkan-headers
        vulkan-loader
        libx11
        libxcursor
        libxfixes
        libxcb
      ];

      # Tools Tendril shells out to. Git and the GitHub CLI are required;
      # xdg-utils opens links and folders.
      runtimeTools = pkgs: with pkgs; [ git gh xdg-utils librsvg ];
    in
    {
      packages = forAll (pkgs: rec {
        tendril = pkgs.buildGoModule {
          pname = "tendril";
          version = builtins.replaceStrings [ "\n" ] [ "" ] (builtins.readFile ./VERSION);
          src = ./.;
          vendorHash = "sha256-MymfaAbJZXX7e5bF48giyGXcTrV0XcJ3Zy5z0Dnwsgk="; # pins the Go module set
          subPackages = [ "cmd/tendril" ];
          ldflags = [ "-s" "-w" "-X main.version=${tendril.version}" ];

          nativeBuildInputs = with pkgs; [ pkg-config makeWrapper ];
          buildInputs = guiLibs pkgs;
          nativeCheckInputs = [ pkgs.git pkgs.neovim ];

          preCheck = ''
            export HOME=$TMPDIR
            git config --global user.name "Tendril Test"
            git config --global user.email "test@tendril.invalid"
          '';
          # Headless GPU rendering is unavailable in the build sandbox.
          checkFlags = [ "-skip=TestRender" ];

          postInstall = ''
            install -Dm644 packaging/tendril.desktop $out/share/applications/dev.tendril.Tendril.desktop
            install -Dm644 assets/tendril.svg $out/share/icons/hicolor/scalable/apps/dev.tendril.Tendril.svg
            install -Dm644 packaging/matugen/tendril.json $out/share/tendril/matugen/tendril.json
            wrapProgram $out/bin/tendril \
              --prefix LD_LIBRARY_PATH : ${pkgs.lib.makeLibraryPath (guiLibs pkgs)} \
              --suffix PATH : ${pkgs.lib.makeBinPath (runtimeTools pkgs)}
          '';

          meta = {
            description = "Native GitHub desktop client for Linux";
            license = pkgs.lib.licenses.gpl3Only;
            mainProgram = "tendril";
            platforms = pkgs.lib.platforms.linux;
          };
        };
        default = tendril;
      });

      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [ go gopls pkg-config gnumake imagemagick ] ++ runtimeTools pkgs ++ guiLibs pkgs;
          LD_LIBRARY_PATH = pkgs.lib.makeLibraryPath (guiLibs pkgs);
        };
      });
    };
}
