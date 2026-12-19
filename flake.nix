{
  description = "Go Shop - Self-hosted grocery store shopping app";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs: rec {
        go-shop = pkgs.callPackage ./nix/package.nix { };
        default = go-shop;
      });

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          buildInputs = with pkgs; [
            go
            gopls
            gotools
            go-tools
            delve
            postgresql # local dev only; the NixOS module uses the system PostgreSQL
            nodejs # node --test scripts/js-tests/*.test.js
            air
            curl
            jq
          ];

          shellHook = ''
            echo "Go Shop development environment"
            echo "templ is pinned in go.mod: run 'go run github.com/a-h/templ/cmd/templ generate'"
            echo "(or 'make generate'). Do not use a templ from nixpkgs."
          '';
        };
      });

      # NixOS module. Its default package is built from this source tree.
      nixosModules.go-shop = { pkgs, lib, ... }: {
        imports = [ ./nix/module.nix ];
        services.go-shop.package = lib.mkDefault self.packages.${pkgs.stdenv.hostPlatform.system}.go-shop;
      };
      nixosModules.default = self.nixosModules.go-shop;
    };
}
