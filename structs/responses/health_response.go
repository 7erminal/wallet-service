package responses

type Health struct {
	Service string
	Status  string
}

type HealthResponseDTO struct {
	StatusCode    int
	Result        *Health
	StatusMessage string
}
