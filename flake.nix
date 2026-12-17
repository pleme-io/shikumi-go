# flake.nix — auto-generated from shikumi-go.caixa.lisp
# Edit caixa source + re-render via:
#   pleme-doc-gen caixa --source shikumi-go.caixa.lisp --out . --force
# Go builders are import-paths returning whole-flake outputs
# (two-stage call at top level, NOT per-system packages).
{
  description = "shikumi-go — caixa-rendered Nix flake";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    substrate = {
      url = "github:pleme-io/substrate";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    flake-parts.url = "github:hercules-ci/flake-parts";
    forge-gen.url = "github:pleme-io/forge-gen";
  };

  outputs = inputs @ { self, nixpkgs, substrate, forge-gen, ... }:
    let
      built = (import substrate.goLibraryFlakeBuilder { inherit nixpkgs; }) {
        name = "shikumi-go";
        version = "0.1.0";
        src = self;
        vendorHash = "sha256-yOorElfDmQBILSt/1jsj6MVAuURda7frbf3CSMz726o=";
      };
      systems = builtins.filter (system: forge-gen.packages ? ${system}) [ "aarch64-darwin" "x86_64-darwin" "x86_64-linux" "aarch64-linux" ];
    in
    built // {
      checks = nixpkgs.lib.genAttrs systems (system: ((built.checks or { }).${system} or { }) // {
        generated-fresh = nixpkgs.legacyPackages.${system}.runCommand "shikumi-go-generated-fresh"
          { nativeBuildInputs = [ forge-gen.packages.${system}.default ]; }
          ''
            cd ${self}
            forge-gen render --manifest forge-gen.toml --check
            touch $out
          '';
      });
    };
}
