{
  description = "Fleet: see what your NixOS hosts are running and what changed";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = {
    self,
    nixpkgs,
    ...
  }: let
    systems = ["x86_64-linux" "aarch64-linux"];
    forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
  in {
    packages = forAllSystems (pkgs: rec {
      ui = pkgs.buildNpmPackage {
        pname = "fleet-ui";
        version = "0.1.0";
        src = ./ui;
        npmDepsHash = "sha256-ye9tWIBJKf+BO43SX4mPqXBbkFuO88JyrpxIECo9R9g=";
        installPhase = "cp -r dist $out";
      };

      # The agent shells out to `nix path-info`, preferring the host's own nix
      # (it matches the daemon), and serves the UI built in.
      agent = pkgs.buildGoModule {
        pname = "fleet-agent";
        version = "0.1.0";
        src = ./.;
        subPackages = ["cmd/fleet-agent"];
        # stdlib only; switch to a real hash once go.sum exists
        vendorHash = null;
        nativeBuildInputs = [pkgs.makeWrapper];
        postInstall = ''
          wrapProgram $out/bin/fleet-agent \
            --suffix PATH : ${pkgs.lib.makeBinPath [pkgs.nix]} \
            --add-flags '-ui ${ui}'
        '';
        meta.mainProgram = "fleet-agent";
      };
      default = agent;
    });

    nixosModules.default = import ./nix/module.nix self;

    devShells = forAllSystems (pkgs: {
      default = pkgs.mkShell {
        packages = with pkgs; [go gopls nodejs jq];
      };
    });

    formatter = forAllSystems (pkgs: pkgs.alejandra);
  };
}
