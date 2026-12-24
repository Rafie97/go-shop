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

      # A VM test that logs in through nginx. scripts/test.sh images runs it
      # inside a nixos/nix container when the machine has /dev/kvm.
      checks = nixpkgs.lib.genAttrs [ "x86_64-linux" "aarch64-linux" ] (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in {
          go-shop-vm = pkgs.testers.runNixOSTest {
            name = "go-shop-vm";
            nodes.machine = { pkgs, ... }: {
              imports = [ self.nixosModules.go-shop ];
              services.go-shop = {
                enable = true;
                domain = "shop.test";
                nginx.enable = true;
                database.createLocally = true;
              };
              environment.systemPackages = [ pkgs.curl ];
            };
            testScript = ''
              import re

              start_all()
              machine.wait_for_unit("postgresql.service")
              machine.wait_for_unit("go-shop.service")
              machine.wait_for_open_port(8080)
              machine.wait_for_unit("nginx.service")
              machine.wait_for_open_port(80)

              code = machine.succeed(
                  "journalctl -u go-shop -o cat | sed -n 's/.*one-time setup code: //p' | tail -n1"
              ).strip()
              assert code, "setup code was not logged"

              status = machine.succeed(
                  "curl -sS -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1/setup/admin "
                  "-H 'Host: shop.test' "
                  f"--data-urlencode setup_code={code} "
                  "--data-urlencode username=owner --data-urlencode name=Owner "
                  "--data-urlencode email=owner@example.com "
                  "--data-urlencode password=ownerpass123 --data-urlencode confirm_password=ownerpass123"
              ).strip()
              assert status == "303", f"setup returned {status}"

              headers = machine.succeed(
                  "curl -sS -D - -o /dev/null -X POST http://127.0.0.1/admin/login "
                  "-H 'Host: shop.test' -d 'username=owner&password=ownerpass123'"
              )
              assert "set-cookie: session=" in headers.lower(), headers
              match = re.search(r"(?im)^set-cookie:\s*(session=[^;]+)", headers)
              assert match, headers
              cookie = match.group(1)

              page = machine.succeed(
                  "curl -fsS http://127.0.0.1/admin/dashboard "
                  "-H 'Host: shop.test' "
                  f"-H 'Cookie: {cookie}'"
              )
              assert "Quick Actions" in page, "dashboard did not load through nginx"

              machine.succeed(
                  "curl -fsS -o /dev/null http://127.0.0.1/static/css/app.css -H 'Host: shop.test'"
              )
            '';
          };
        });
    };
}
