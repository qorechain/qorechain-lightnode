package pqc

// chainForgeryHash is sha256 of the chain's TrivialForgeryMLDSA87 (core
// fix/v330-g2 213af5a) for the key rho = 0..31, every t1 coefficient 512, and
// the probe message, taken by running the chain's own function.
const chainForgeryHash = "1127242cf1cb77678e33d23dd60cfd6aad788952a74fc027f7dcca8907ce5478"
